package dbfs

import (
	"context"
	"fmt"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

// GetStoragePolicy returns the storage policy mounted on the given folder (if any),
// the effective redundant copies and the effective policy used for new uploads.
func (f *DBFS) GetStoragePolicy(ctx context.Context, uri *fs.URI) (*fs.StoragePolicyMount, error) {
	navigator, err := f.getNavigator(ctx, uri, NavigatorCapabilityInfo)
	if err != nil {
		return nil, err
	}

	target, err := f.getFileByPath(ctx, navigator, uri)
	if err != nil {
		return nil, fmt.Errorf("failed to get target folder: %w", err)
	}

	if target.Type() != types.FileTypeFolder {
		return nil, fs.ErrNotSupportedAction.WithError(fmt.Errorf("storage policy can only be mounted on folders"))
	}

	sc, _ := inventory.InheritTx(ctx, f.storagePolicyClient)
	res := &fs.StoragePolicyMount{}
	if target.Model.StoragePolicyFiles > 0 {
		mounted, err := sc.GetPolicyByID(ctx, target.Model.StoragePolicyFiles)
		if err != nil {
			f.l.Warning("Failed to get mounted storage policy %d for folder %q: %s", target.Model.StoragePolicyFiles, target.Model.Name, err)
		} else {
			res.Mounted = mounted
		}
	} else {
		// Report which ancestor folder provides the effective mount, if any.
		for _, candidate := range target.Ancestors() {
			if candidate.Type() == types.FileTypeFolder && candidate.Model.StoragePolicyFiles > 0 {
				res.InheritedFrom = candidate.Uri(false).String()
				break
			}
		}
	}

	res.Effective, res.Mirrors, err = f.getPreferredPolicyConfig(ctx, target)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// GetReplicaPolicyIDs returns the effective redundant policy IDs configured for a path.
func (f *DBFS) GetReplicaPolicyIDs(ctx context.Context, uri *fs.URI) ([]int, error) {
	navigator, err := f.getNavigator(ctx, uri, NavigatorCapabilityInfo)
	if err != nil {
		return nil, err
	}

	target, err := f.getFileByPath(ctx, navigator, uri)
	if err != nil {
		return nil, fmt.Errorf("failed to get target file: %w", err)
	}

	return f.getEffectiveMirrorPolicyIDs(target), nil
}

// MountStoragePolicy mounts the given storage policy on a folder, or clears the mount
// if policyID is zero. Existing files are not affected, only new uploads will use it.
// mirrorPolicyIDs lists additional policies that receive a redundant copy of new uploads.
func (f *DBFS) MountStoragePolicy(ctx context.Context, uri *fs.URI, policyID int, mirrorPolicyIDs []int) error {
	navigator, err := f.getNavigator(ctx, uri, NavigatorCapabilityModifyProps, NavigatorCapabilityLockFile)
	if err != nil {
		return err
	}

	target, err := f.getFileByPath(ctx, navigator, uri)
	if err != nil {
		return fmt.Errorf("failed to get target folder: %w", err)
	}

	if target.Type() != types.FileTypeFolder {
		return fs.ErrNotSupportedAction.WithError(fmt.Errorf("storage policy can only be mounted on folders"))
	}

	if target.OwnerID() != f.user.ID && !f.user.Edges.Group.Permissions.Enabled(int(types.GroupPermissionIsAdmin)) {
		return fs.ErrOwnerOnly.WithError(fmt.Errorf("only file owner can mount storage policy"))
	}

	if policyID <= 0 && len(mirrorPolicyIDs) > 0 {
		return serializer.NewError(serializer.CodeParamErr, "A primary storage policy is required to configure redundant copies", nil)
	}

	sc, _ := inventory.InheritTx(ctx, f.storagePolicyClient)
	if policyID > 0 {
		if _, err := sc.GetPolicyByID(ctx, policyID); err != nil {
			return serializer.NewError(serializer.CodePolicyNotExist, "Storage policy not found", err)
		}

		owner := target.Owner()
		if owner != nil && owner.Edges.Group != nil {
			available, err := sc.IsPolicyAvailableToGroup(ctx, owner.Edges.Group, policyID)
			if err != nil {
				return serializer.NewError(serializer.CodeDBError, "Failed to validate storage policy", err)
			}
			if !available {
				return serializer.NewError(serializer.CodePolicyNotAllowed, "Storage policy is not available to the folder owner's group", nil)
			}
		}

		for _, mirrorID := range mirrorPolicyIDs {
			if mirrorID == policyID {
				continue
			}

			mirror, err := sc.GetPolicyByID(ctx, mirrorID)
			if err != nil {
				return serializer.NewError(serializer.CodePolicyNotExist, fmt.Sprintf("Replica storage policy %d not found", mirrorID), err)
			}
			if isVirtualPolicy(mirror) {
				return serializer.NewError(serializer.CodePolicyNotAllowed, fmt.Sprintf("Storage policy %q cannot be used as a replica", mirror.Name), nil)
			}

			if owner != nil && owner.Edges.Group != nil {
				available, err := sc.IsPolicyAvailableToGroup(ctx, owner.Edges.Group, mirrorID)
				if err != nil {
					return serializer.NewError(serializer.CodeDBError, "Failed to validate replica storage policy", err)
				}
				if !available {
					return serializer.NewError(serializer.CodePolicyNotAllowed, fmt.Sprintf("Replica storage policy %q is not available to the folder owner's group", mirror.Name), nil)
				}
			}
		}
	}

	// Lock target
	lr := &LockByPath{target.Uri(true), target, target.Type(), ""}
	ls, err := f.acquireByPath(ctx, -1, f.user, true, fs.LockApp(fs.ApplicationUpdateMetadata), lr)
	defer func() { _ = f.Release(ctx, ls) }()
	if err != nil {
		return err
	}

	if err := f.fileClient.SetStoragePolicy(ctx, target.Model, policyID, mirrorPolicyIDs); err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to update folder storage policy", err)
	}

	target.Model.StoragePolicyFiles = policyID
	target.Model.MirrorPolicies = normalizeMirrorPolicyIDs(mirrorPolicyIDs, policyID)
	return nil
}

// getPreferredPolicyConfig resolves both the effective primary policy and the
// effective set of redundant policies for a target file or folder.
func (f *DBFS) getPreferredPolicyConfig(ctx context.Context, file *File) (*ent.StoragePolicy, []*ent.StoragePolicy, error) {
	primary, err := f.getPreferredPolicy(ctx, file)
	if err != nil {
		return nil, nil, err
	}

	mirrorIDs := f.getEffectiveMirrorPolicyIDs(file)
	mirrors := f.resolveMirrorPolicies(ctx, mirrorIDs, primary, file.Owner())
	return primary, mirrors, nil
}

// getEffectiveMirrorPolicyIDs returns the mirror configuration of the closest
// ancestor folder with a mounted storage policy. A folder with a mount and an empty
// mirror list intentionally overrides the mirrors inherited from its parents.
func (f *DBFS) getEffectiveMirrorPolicyIDs(file *File) []int {
	if file == nil {
		return nil
	}

	if file.Type() == types.FileTypeFolder && file.Model.StoragePolicyFiles > 0 {
		return file.Model.MirrorPolicies
	}

	for _, candidate := range file.AncestorsChain() {
		if candidate == nil || candidate.Type() != types.FileTypeFolder {
			continue
		}
		if candidate.Model.StoragePolicyFiles > 0 {
			return candidate.Model.MirrorPolicies
		}
	}

	return nil
}

// resolveMirrorPolicies loads and validates the configured mirror policies. Virtual
// policies (load balance) are not accepted as replicas because they do not point to a
// concrete storage backend.
func (f *DBFS) resolveMirrorPolicies(ctx context.Context, ids []int, primary *ent.StoragePolicy, owner *ent.User) []*ent.StoragePolicy {
	if len(ids) == 0 {
		return nil
	}

	sc, _ := inventory.InheritTx(ctx, f.storagePolicyClient)
	res := make([]*ent.StoragePolicy, 0, len(ids))
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 || (primary != nil && id == primary.ID) {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}

		policy, err := sc.GetPolicyByID(ctx, id)
		if err != nil {
			f.l.Warning("Failed to load replica storage policy %d: %s", id, err)
			continue
		}
		if isVirtualPolicy(policy) {
			f.l.Warning("Storage policy %q is virtual and cannot be used as a replica", policy.Name)
			continue
		}

		if owner != nil && owner.Edges.Group != nil {
			available, err := sc.IsPolicyAvailableToGroup(ctx, owner.Edges.Group, id)
			if err != nil {
				f.l.Warning("Failed to validate replica storage policy %d: %s", id, err)
				continue
			}
			if !available {
				f.l.Warning("Replica storage policy %d is not available to the owner group", id)
				continue
			}
		}

		res = append(res, policy)
	}

	return res
}

func normalizeMirrorPolicyIDs(ids []int, primary int) []int {
	seen := make(map[int]struct{}, len(ids))
	res := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || id == primary {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		res = append(res, id)
	}
	return res
}

func isVirtualPolicy(policy *ent.StoragePolicy) bool {
	return policy != nil && policy.Type == types.PolicyTypeLoadBalance
}
