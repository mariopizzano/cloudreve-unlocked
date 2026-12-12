package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/dbfs"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/samber/lo"
	"golang.org/x/tools/container/intsets"
)

type (
	// ReplicaTask writes a redundant copy of an entity to one or more storage
	// policies. It is idempotent and safe to resume after a partial failure.
	ReplicaTask struct {
		*queue.DBTask
	}
	ReplicaTaskState struct {
		EntityID  int    `json:"entity_id"`
		PolicyIDs []int  `json:"policy_ids"`
		URI       string `json:"uri"`
	}
)

func init() {
	queue.RegisterResumableTaskFactory(queue.ReplicaTaskType, NewReplicaTaskFromModel)
}

func NewReplicaTaskFromModel(t *ent.Task) queue.Task {
	return &ReplicaTask{
		DBTask: &queue.DBTask{
			Task: t,
		},
	}
}

func newReplicaTask(ctx context.Context, owner *ent.User, entityID int, policyIDs []int, uri string) (queue.Task, error) {
	state := &ReplicaTaskState{
		EntityID:  entityID,
		PolicyIDs: policyIDs,
		URI:       uri,
	}
	stateBytes, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal replica task state: %w", err)
	}

	return &ReplicaTask{
		DBTask: &queue.DBTask{
			Task: &ent.Task{
				Type:          queue.ReplicaTaskType,
				CorrelationID: logging.CorrelationID(ctx),
				PrivateState:  string(stateBytes),
				PublicState:   &types.TaskPublicState{},
			},
			DirectOwner: owner,
		},
	}, nil
}

func (t *ReplicaTask) Do(ctx context.Context) (task.Status, error) {
	state := &ReplicaTaskState{}
	if err := json.Unmarshal([]byte(t.State()), state); err != nil {
		return task.StatusError, fmt.Errorf("failed to unmarshal replica task state: %w", err)
	}

	dep := dependency.FromContext(ctx)
	user := inventory.UserFromContext(ctx)
	if user == nil {
		return task.StatusError, fmt.Errorf("replica task has no owner")
	}

	fm := NewFileManager(dep, user).(*manager)
	defer fm.Recycle()

	uri, err := fs.NewUriFromString(state.URI)
	if err != nil {
		return task.StatusError, fmt.Errorf("invalid replica task uri %q: %w", state.URI, err)
	}

	if err := fm.ReplicateEntity(ctx, state.EntityID, state.PolicyIDs, uri); err != nil {
		return task.StatusError, err
	}

	return task.StatusCompleted, nil
}

// ReplicateEntity writes the given entity to every target policy, recording one
// entity_replicas row per copy. Successfully replicated policies are skipped on retry.
func (m *manager) ReplicateEntity(ctx context.Context, entityID int, policyIDs []int, uri *fs.URI) error {
	if len(policyIDs) == 0 {
		return nil
	}
	if m.user == nil {
		return fmt.Errorf("replication requires an owner")
	}

	entity, err := m.fs.GetEntity(ctx, entityID)
	if err != nil {
		return fmt.Errorf("failed to load entity %d: %w", entityID, err)
	}

	existing, err := m.dep.FileClient().GetEntityReplicas(ctx, entityID)
	if err != nil {
		m.l.Warning("Failed to load existing replicas of entity %d: %s", entityID, err)
	}

	ae := serializer.NewAggregateError()
	for _, policyID := range policyIDs {
		if policyID == entity.PolicyID() {
			continue
		}

		if replica, ok := findReplica(existing, policyID); ok && replica.Status == types.ReplicaStatusReady {
			continue
		}

		if err := m.replicateEntityToPolicy(ctx, entity, uri, policyID, existing); err != nil {
			ae.Add(fmt.Sprintf("policy %d", policyID), err)
		}
	}

	return ae.Aggregate()
}

func (m *manager) replicateEntityToPolicy(ctx context.Context, entity fs.Entity, uri *fs.URI, policyID int, existing []*ent.EntityReplica) error {
	target, err := m.policyClient.GetPolicyByID(ctx, policyID)
	if err != nil {
		return fmt.Errorf("failed to load replica policy %d: %w", policyID, err)
	}
	if target.Type == types.PolicyTypeLoadBalance {
		return fmt.Errorf("policy %d is virtual and cannot hold a replica", policyID)
	}

	replica, _ := findReplica(existing, policyID)
	savePath := ""
	if replica != nil {
		savePath = replica.Source
	}
	if savePath == "" {
		savePath = dbfs.GenerateSavePathForPolicy(target, uri, m.user)
	}

	source, err := m.GetEntitySource(ctx, entity.ID())
	if err != nil {
		return fmt.Errorf("failed to open source entity: %w", err)
	}
	defer source.Close()

	var (
		reader     io.ReadCloser = source
		seeker     io.Seeker     = source
		storedMeta *types.EncryptMetadata
	)

	if target.Settings != nil && target.Settings.Encryption {
		cryptor, err := m.dep.EncryptorFactory(ctx)(types.CipherAES256CTR)
		if err != nil {
			return fmt.Errorf("failed to create encryptor: %w", err)
		}

		meta, err := cryptor.GenerateMetadata(ctx)
		if err != nil {
			return fmt.Errorf("failed to generate encryption metadata: %w", err)
		}
		if err := cryptor.LoadMetadata(ctx, meta); err != nil {
			return fmt.Errorf("failed to load encryption metadata: %w", err)
		}
		if err := cryptor.SetSource(source, source, entity.Size(), 0); err != nil {
			return fmt.Errorf("failed to initialize encryptor source: %w", err)
		}

		reader = cryptor
		seeker = cryptor
		storedMeta = &types.EncryptMetadata{
			Algorithm: meta.Algorithm,
			Key:       meta.Key,
			IV:        meta.IV,
		}
	}

	var props *types.EntityProps
	if storedMeta != nil {
		props = &types.EntityProps{EncryptMetadata: storedMeta}
	}

	replica, err = m.dep.FileClient().CreateEntityReplica(ctx, entity.ID(), policyID, savePath, entity.Size(), props)
	if err != nil {
		return fmt.Errorf("failed to create replica record: %w", err)
	}

	driver, err := m.GetStorageDriver(ctx, target)
	if err != nil {
		_, _ = m.dep.FileClient().UpdateEntityReplica(ctx, replica, types.ReplicaStatusError, err.Error())
		return fmt.Errorf("failed to get destination driver: %w", err)
	}

	req := &fs.UploadRequest{
		Props: &fs.UploadProps{
			Uri:      uri,
			Size:     entity.Size(),
			SavePath: savePath,
			MimeType: m.dep.MimeDetector(ctx).TypeByName(uri.Name()),
		},
		File:   reader,
		Seeker: seeker,
	}

	if err := driver.Put(ctx, req); err != nil {
		_, _ = m.dep.FileClient().UpdateEntityReplica(ctx, replica, types.ReplicaStatusError, err.Error())
		if _, delErr := driver.Delete(ctx, savePath); delErr != nil {
			m.l.Warning("Failed to clean up orphaned replica object %q: %s", savePath, delErr)
		}
		return fmt.Errorf("failed to write replica object: %w", err)
	}

	if _, err := m.dep.FileClient().UpdateEntityReplica(ctx, replica, types.ReplicaStatusReady, ""); err != nil {
		return fmt.Errorf("failed to mark replica as ready: %w", err)
	}

	m.l.Info("Replicated entity %d to policy %d (%s)", entity.ID(), policyID, savePath)
	return nil
}

// recycleEntityReplicas removes the physical objects backing redundant copies of the
// given entities. Errors are aggregated so a failing policy does not block the others.
func (m *manager) recycleEntityReplicas(ctx context.Context, entityIDs []int) error {
	if len(entityIDs) == 0 {
		return nil
	}

	replicas, err := m.dep.FileClient().GetEntityReplicasByIDs(ctx, entityIDs...)
	if err != nil {
		return err
	}
	if len(replicas) == 0 {
		return nil
	}

	ae := serializer.NewAggregateError()
	grouped := lo.GroupBy(replicas, func(replica *ent.EntityReplica) int {
		return replica.StoragePolicyID
	})

	for policyID, policyReplicas := range grouped {
		policy, err := m.policyClient.GetPolicyByID(ctx, policyID)
		if err != nil {
			m.l.Warning("Failed to load replica policy %d during cleanup: %s", policyID, err)
			continue
		}

		d, err := m.GetStorageDriver(ctx, policy)
		if err != nil {
			m.l.Warning("Failed to get replica driver for policy %d during cleanup: %s", policyID, err)
			continue
		}

		sources := lo.Map(policyReplicas, func(replica *ent.EntityReplica, _ int) string {
			return replica.Source
		})
		if _, err := d.Delete(ctx, sources...); err != nil {
			ae.Add(fmt.Sprintf("policy %d", policyID), err)
		}
	}

	return ae.Aggregate()
}

// BackfillReplicas walks the given paths and enqueues a replication task for every
// version entity of every file, using the mirror configuration effective for that file.
func (m *manager) BackfillReplicas(ctx context.Context, paths []string) (int, int, error) {
	if m.user == nil {
		return 0, 0, fmt.Errorf("backfill requires an owner")
	}

	files := 0
	entities := 0

	for _, raw := range paths {
		uri, err := fs.NewUriFromString(raw)
		if err != nil {
			return files, entities, fmt.Errorf("invalid path %q: %w", raw, err)
		}

		err = m.Walk(ctx, uri, intsets.MaxInt, func(file fs.File, level int) error {
			if file.Type() != types.FileTypeFile || file.IsSymbolic() {
				return nil
			}

			fileWithEntities, err := m.Get(ctx, file.Uri(false), dbfs.WithFileEntities())
			if err != nil {
				return fmt.Errorf("failed to load entities for %q: %w", file.Uri(false).String(), err)
			}

			policyIDs, err := m.fs.GetReplicaPolicyIDs(ctx, file.Uri(false))
			if err != nil {
				return fmt.Errorf("failed to resolve replica policies for %q: %w", file.Uri(false).String(), err)
			}
			if len(policyIDs) == 0 {
				return nil
			}

			queued := false
			for _, entity := range fileWithEntities.Entities() {
				if entity.Type() != types.EntityTypeVersion || entity.Size() == 0 {
					continue
				}

				t, err := newReplicaTask(ctx, m.user, entity.ID(), policyIDs, file.Uri(false).String())
				if err != nil {
					return err
				}
				if err := m.dep.EntityRecycleQueue(ctx).QueueTask(ctx, t); err != nil {
					return fmt.Errorf("failed to queue replica task: %w", err)
				}

				entities++
				queued = true
			}

			if queued {
				files++
			}
			return nil
		}, dbfs.WithFileEntities())
		if err != nil {
			return files, entities, err
		}
	}

	return files, entities, nil
}

func findReplica(replicas []*ent.EntityReplica, policyID int) (*ent.EntityReplica, bool) {
	for _, replica := range replicas {
		if replica.StoragePolicyID == policyID {
			return replica, true
		}
	}
	return nil, false
}

// queueReplication enqueues redundant copies for a completed upload session.
func (m *manager) queueReplication(ctx context.Context, session *fs.UploadSession) {
	if m.stateless || session == nil || len(session.MirrorPolicyIDs) == 0 || session.EntityID == 0 {
		return
	}

	owner := inventory.UserFromContext(ctx)
	if owner == nil {
		owner = m.user
	}
	if owner == nil {
		m.l.Warning("Skip replication for entity %d: owner not available", session.EntityID)
		return
	}

	t, err := newReplicaTask(ctx, owner, session.EntityID, session.MirrorPolicyIDs, session.Props.Uri.String())
	if err != nil {
		m.l.Warning("Failed to create replica task for entity %d: %s", session.EntityID, err)
		return
	}

	if err := m.dep.EntityRecycleQueue(ctx).QueueTask(ctx, t); err != nil {
		m.l.Warning("Failed to queue replica task for entity %d: %s", session.EntityID, err)
	}
}

// resolveReadableEntity returns the primary entity when it is usable, otherwise a
// ready replica. The synthetic replica entity keeps the original entity ID so caches
// and audit logs remain coherent.
func (m *manager) resolveReadableEntity(ctx context.Context, entity fs.Entity) (fs.Entity, *ent.StoragePolicy, driver.Handler, error) {
	policy, handler, err := m.getEntityPolicyDriver(ctx, entity, nil)
	if err == nil && m.entityLooksReadable(ctx, entity, handler) {
		return entity, policy, handler, nil
	}

	primaryErr := err
	replicas, rerr := m.dep.FileClient().GetEntityReplicas(ctx, entity.ID())
	if rerr != nil {
		m.l.Warning("Failed to load replicas of entity %d: %s", entity.ID(), rerr)
	}

	for _, replica := range replicas {
		if replica.Status != types.ReplicaStatusReady {
			continue
		}

		replicaEntity := fs.NewReplicaEntity(replica)
		policy, handler, err := m.getEntityPolicyDriver(ctx, replicaEntity, nil)
		if err != nil {
			continue
		}
		if !m.entityLooksReadable(ctx, replicaEntity, handler) {
			continue
		}

		m.l.Warning("Primary entity %d is unavailable, serving replica from policy %d", entity.ID(), replica.StoragePolicyID)
		return replicaEntity, policy, handler, nil
	}

	if primaryErr == nil {
		primaryErr = fs.ErrEntityNotExist
	}

	return nil, nil, nil, fmt.Errorf("no readable copy of entity %d: %w", entity.ID(), primaryErr)
}

func (m *manager) entityLooksReadable(ctx context.Context, entity fs.Entity, handler driver.Handler) bool {
	if handler == nil {
		return true
	}

	caps := handler.Capabilities()
	if caps == nil || caps.StaticFeatures == nil ||
		!caps.StaticFeatures.Enabled(int(driver.HandlerCapabilityInboundGet)) {
		return true
	}

	path := handler.LocalPath(ctx, entity.Source())
	if path == "" {
		return true
	}

	if _, err := os.Stat(path); err != nil {
		return false
	}

	return true
}
