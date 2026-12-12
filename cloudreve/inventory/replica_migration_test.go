package inventory

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/ent/enttest"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/stretchr/testify/require"
)

func TestMigrateEntityReplicasIsIdempotent(t *testing.T) {
	ctx := context.Background()
	client := enttest.Open(t, "sqlite3", filepath.Join(t.TempDir(), "replica-migration.db"))
	t.Cleanup(func() { require.NoError(t, client.Close()) })

	require.NoError(t, migrateEntityReplicas(client, ctx))
	require.NoError(t, migrateEntityReplicas(client, ctx))

	group, err := client.Group.Create().
		SetName("users").
		SetPermissions(&boolset.BooleanSet{}).
		SetMaxStorage(1 << 30).
		Save(ctx)
	require.NoError(t, err)
	user, err := client.User.Create().
		SetEmail("migration@example.com").
		SetNick("migration").
		SetGroupID(group.ID).
		Save(ctx)
	require.NoError(t, err)

	policy, err := client.StoragePolicy.Create().
		SetName("local").
		SetType(types.PolicyTypeLocal).
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	folder, err := client.File.Create().
		SetName("folder").
		SetOwnerID(user.ID).
		SetType(int(types.FileTypeFolder)).
		SetStoragePolicyFiles(policy.ID).
		SetMirrorPolicies([]int{policy.ID + 1}).
		Save(ctx)
	require.NoError(t, err)
	require.Equal(t, []int{policy.ID + 1}, folder.MirrorPolicies)
}
