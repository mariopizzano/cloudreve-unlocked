package inventory

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/enttest"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/stretchr/testify/require"
)

func newReplicaFixture(t *testing.T) (*ent.Client, *fileClient, *ent.User, *ent.File, *ent.StoragePolicy, *ent.StoragePolicy, *ent.StoragePolicy) {
	t.Helper()
	ctx := context.Background()
	client := enttest.Open(t, "sqlite3", filepath.Join(t.TempDir(), "replicas.db"))
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	require.NoError(t, client.Schema.Create(ctx))

	group, err := client.Group.Create().
		SetName("users").
		SetPermissions(&boolset.BooleanSet{}).
		SetMaxStorage(1 << 30).
		Save(ctx)
	require.NoError(t, err)

	user, err := client.User.Create().
		SetEmail("replica@example.com").
		SetNick("replica").
		SetGroupID(group.ID).
		Save(ctx)
	require.NoError(t, err)

	makePolicy := func(name string) *ent.StoragePolicy {
		p, err := client.StoragePolicy.Create().
			SetName(name).
			SetType(types.PolicyTypeLocal).
			SetDirNameRule("uploads").
			SetFileNameRule("{originname}").
			SetSettings(&types.PolicySetting{}).
			Save(ctx)
		require.NoError(t, err)
		return p
	}
	primary := makePolicy("primary")
	replica := makePolicy("replica")
	third := makePolicy("third")

	folder, err := client.File.Create().
		SetName("folder").
		SetOwnerID(user.ID).
		SetType(int(types.FileTypeFolder)).
		Save(ctx)
	require.NoError(t, err)

	return client, NewFileClient(client, conf.SQLiteDB, nil).(*fileClient), user, folder, primary, replica, third
}

func TestSetStoragePolicyNormalizesMirrors(t *testing.T) {
	ctx := context.Background()
	_, fc, _, folder, primary, replica, _ := newReplicaFixture(t)

	require.NoError(t, fc.SetStoragePolicy(ctx, folder, primary.ID, []int{replica.ID, replica.ID, primary.ID, 0}))
	reloaded, err := fc.GetByID(ctx, folder.ID)
	require.NoError(t, err)
	require.Equal(t, primary.ID, reloaded.StoragePolicyFiles)
	require.Equal(t, []int{replica.ID}, reloaded.MirrorPolicies)

	require.NoError(t, fc.SetStoragePolicy(ctx, folder, 0, []int{replica.ID}))
	reloaded, err = fc.GetByID(ctx, folder.ID)
	require.NoError(t, err)
	require.Zero(t, reloaded.StoragePolicyFiles)
	require.Empty(t, reloaded.MirrorPolicies)
}

func TestStoragePolicyUsageIncludesMirrors(t *testing.T) {
	ctx := context.Background()
	_, fc, _, folder, primary, replica, third := newReplicaFixture(t)

	require.NoError(t, fc.SetStoragePolicy(ctx, folder, primary.ID, []int{replica.ID}))

	used, err := fc.IsStoragePolicyUsedByFolders(ctx, primary.ID)
	require.NoError(t, err)
	require.True(t, used)

	used, err = fc.IsStoragePolicyUsedByFolders(ctx, replica.ID)
	require.NoError(t, err)
	require.True(t, used)

	used, err = fc.IsStoragePolicyUsedByFolders(ctx, third.ID)
	require.NoError(t, err)
	require.False(t, used)
}

func TestEntityReplicaLifecycleAndCascade(t *testing.T) {
	ctx := context.Background()
	client, fc, user, _, primary, replica, third := newReplicaFixture(t)

	entity, err := client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource("uploads/primary.bin").
		SetSize(42).
		SetReferenceCount(1).
		SetStoragePolicyID(primary.ID).
		SetUserID(user.ID).
		Save(ctx)
	require.NoError(t, err)

	row, err := fc.CreateEntityReplica(ctx, entity.ID, replica.ID, "uploads/replica.bin", 42, nil)
	require.NoError(t, err)
	require.Equal(t, types.ReplicaStatusPending, row.Status)

	// Idempotent creation must not create a second row.
	row, err = fc.CreateEntityReplica(ctx, entity.ID, replica.ID, "uploads/replica.bin", 42, nil)
	require.NoError(t, err)
	rows, err := fc.GetEntityReplicas(ctx, entity.ID)
	require.NoError(t, err)
	require.Len(t, rows, 1)

	row, err = fc.UpdateEntityReplica(ctx, row, types.ReplicaStatusReady, "")
	require.NoError(t, err)
	require.Equal(t, types.ReplicaStatusReady, row.Status)
	require.NotNil(t, row.VerifiedAt)

	used, err := fc.IsStoragePolicyUsedByReplicas(ctx, replica.ID)
	require.NoError(t, err)
	require.True(t, used)
	used, err = fc.IsStoragePolicyUsedByReplicas(ctx, third.ID)
	require.NoError(t, err)
	require.False(t, used)

	_, err = fc.CreateEntityReplica(ctx, entity.ID, third.ID, "uploads/third.bin", 42, nil)
	require.NoError(t, err)
	rows, err = fc.GetEntityReplicasByIDs(ctx, entity.ID)
	require.NoError(t, err)
	require.Len(t, rows, 2)

	// Hard-deleting an entity must remove replica rows too.
	_, err = fc.RemoveEntitiesByID(ctx, entity.ID)
	require.NoError(t, err)
	count, err := client.EntityReplica.Query().Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestPolicyUsageCountIncludesReplicas(t *testing.T) {
	ctx := context.Background()
	client, fc, user, _, primary, replica, _ := newReplicaFixture(t)

	entity, err := client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource("uploads/primary.bin").
		SetSize(123).
		SetReferenceCount(1).
		SetStoragePolicyID(primary.ID).
		SetUserID(user.ID).
		Save(ctx)
	require.NoError(t, err)

	_, err = fc.CreateEntityReplica(ctx, entity.ID, replica.ID, "uploads/replica.bin", 123, nil)
	require.NoError(t, err)

	count, size, err := fc.CountEntityByStoragePolicyID(ctx, replica.ID)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, 123, size)
}

func TestRelocateEntityRepointsReplicas(t *testing.T) {
	ctx := context.Background()
	client, fc, user, folder, primary, replica, target := newReplicaFixture(t)

	entity, err := client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource("uploads/old.bin").
		SetSize(7).
		SetReferenceCount(1).
		SetStoragePolicyID(primary.ID).
		SetUserID(user.ID).
		Save(ctx)
	require.NoError(t, err)

	fileModel, err := client.File.Create().
		SetName("old.bin").
		SetOwnerID(user.ID).
		SetParent(folder).
		SetType(int(types.FileTypeFile)).
		SetSize(7).
		SetPrimaryEntity(entity.ID).
		SetStoragePolicyFiles(primary.ID).
		AddEntities(entity).
		Save(ctx)
	require.NoError(t, err)

	_, err = fc.CreateEntityReplica(ctx, entity.ID, replica.ID, "uploads/replica.bin", 7, nil)
	require.NoError(t, err)

	relocated, err := fc.RelocateEntity(ctx, fileModel.ID, entity.ID, RelocateEntityParameters{
		NewSource:       "uploads/new.bin",
		StoragePolicyID: target.ID,
		DeleteSource:    true,
	})
	require.NoError(t, err)
	require.NotEqual(t, entity.ID, relocated.ID)

	rows, err := fc.GetEntityReplicas(ctx, relocated.ID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, replica.ID, rows[0].StoragePolicyID)
	require.Equal(t, relocated.ID, rows[0].EntityID)
}
