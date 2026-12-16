package admin

import (
	"encoding/gob"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
)

type ListShareResponse struct {
	Pagination *inventory.PaginationResults `json:"pagination"`
	Shares     []GetShareResponse           `json:"shares"`
}

type GetShareResponse struct {
	*ent.Share
	UserHashID string `json:"user_hash_id,omitempty"`
	ShareLink  string `json:"share_link,omitempty"`
}

type ListTaskResponse struct {
	Pagination *inventory.PaginationResults `json:"pagination"`
	Tasks      []GetTaskResponse            `json:"tasks"`
}

type GetTaskResponse struct {
	*ent.Task
	UserHashID string         `json:"user_hash_id,omitempty"`
	TaskHashID string         `json:"task_hash_id,omitempty"`
	Summary    *queue.Summary `json:"summary,omitempty"`
	Node       *ent.Node      `json:"node,omitempty"`
}

type ListEntityResponse struct {
	Pagination *inventory.PaginationResults `json:"pagination"`
	Entities   []GetEntityResponse          `json:"entities"`
}

type GetEntityResponse struct {
	*ent.Entity
	UserHashID    string         `json:"user_hash_id,omitempty"`
	UserHashIDMap map[int]string `json:"user_hash_id_map,omitempty"`
}

type ListFileResponse struct {
	Pagination *inventory.PaginationResults `json:"pagination"`
	Files      []GetFileResponse            `json:"files"`
}

type GetFileResponse struct {
	*ent.File
	UserHashID    string         `json:"user_hash_id,omitempty"`
	FileHashID    string         `json:"file_hash_id,omitempty"`
	DirectLinkMap map[int]string `json:"direct_link_map,omitempty"`
}

type ListUserResponse struct {
	Pagination *inventory.PaginationResults `json:"pagination"`
	Users      []GetUserResponse            `json:"users"`
}

type GetUserResponse struct {
	*ent.User
	HashID       string       `json:"hash_id,omitempty"`
	TwoFAEnabled bool         `json:"two_fa_enabled,omitempty"`
	Capacity     *fs.Capacity `json:"capacity,omitempty"`
}

type GetNodeResponse struct {
	*ent.Node
}

// StoragePolicyBrief is the admin-safe representation of a storage policy used in
// group responses. It never exposes credentials or provider-specific details.
type StoragePolicyBrief struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	MaxSize int64  `json:"max_size"`
}

type GroupEdges struct {
	StoragePolicies *StoragePolicyBrief `json:"storage_policies,omitempty"`
}

type GetGroupResponse struct {
	*ent.Group
	// Edges shadows the embedded entity edge so the full ent.StoragePolicy is never
	// serialized. It keeps the same shape the frontend already consumes.
	Edges             GroupEdges           `json:"edges"`
	StoragePolicyPool []StoragePolicyBrief `json:"storage_policy_pool"`
	TotalUsers        int                  `json:"total_users"`
}

func BuildStoragePolicyBrief(policy *ent.StoragePolicy) *StoragePolicyBrief {
	if policy == nil {
		return nil
	}
	return &StoragePolicyBrief{
		ID:      policy.ID,
		Name:    policy.Name,
		Type:    policy.Type,
		MaxSize: policy.MaxSize,
	}
}

func BuildGroupResponse(group *ent.Group, pool []*ent.StoragePolicy) *GetGroupResponse {
	res := &GetGroupResponse{
		Group:             group,
		StoragePolicyPool: make([]StoragePolicyBrief, 0, len(pool)),
	}

	for _, policy := range pool {
		res.StoragePolicyPool = append(res.StoragePolicyPool, *BuildStoragePolicyBrief(policy))
		if policy.ID == group.StoragePolicyID {
			res.Edges.StoragePolicies = BuildStoragePolicyBrief(policy)
		}
	}

	if res.Edges.StoragePolicies == nil && len(pool) > 0 {
		res.Edges.StoragePolicies = BuildStoragePolicyBrief(pool[0])
	}

	return res
}

type OauthCredentialStatus struct {
	Valid           bool       `json:"valid"`
	LastRefreshTime *time.Time `json:"last_refresh_time"`
}

type GetStoragePolicyResponse struct {
	*ent.StoragePolicy
	EntitiesCount int `json:"entities_count,omitempty"`
	EntitiesSize  int `json:"entities_size,omitempty"`
	// MemberPolicies is the expanded list of member policies for a load_balance policy.
	MemberPolicies []*ent.StoragePolicy `json:"member_policies,omitempty"`
}

type ListNodeResponse struct {
	Pagination *inventory.PaginationResults `json:"pagination"`
	Nodes      []*ent.Node                  `json:"nodes"`
}

type ListPolicyResponse struct {
	Pagination *inventory.PaginationResults `json:"pagination"`
	Policies   []*ent.StoragePolicy         `json:"policies"`
}

type StoragePolicyOverviewResponse struct {
	Policies []StoragePolicyOverviewItem  `json:"policies"`
	Groups   []StoragePolicyGroupOverview `json:"groups"`
}

type StoragePolicyOverviewItem struct {
	ID             int                          `json:"id"`
	EntitiesCount  int                          `json:"entities_count"`
	EntitiesSize   int64                        `json:"entities_size"`
	MountedFolders []StoragePolicyMountedFolder `json:"mounted_folders"`
	DefaultGroups  []string                     `json:"default_groups"`
	PoolGroups     []string                     `json:"pool_groups"`
}

type StoragePolicyMountedFolder struct {
	ID        int    `json:"id"`
	Path      string `json:"path"`
	OwnerID   int    `json:"owner_id"`
	MirrorIDs []int  `json:"mirror_ids,omitempty"`
}

type StoragePolicyRef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type StoragePolicyGroupOverview struct {
	ID                int                `json:"id"`
	Name              string             `json:"name"`
	DefaultPolicyID   int                `json:"default_policy_id"`
	DefaultPolicyName string             `json:"default_policy_name"`
	DefaultPolicyType string             `json:"default_policy_type"`
	Pool              []StoragePolicyRef `json:"pool"`
}

type QueueMetric struct {
	Name            setting.QueueType `json:"name"`
	BusyWorkers     int               `json:"busy_workers"`
	SuccessTasks    int               `json:"success_tasks"`
	FailureTasks    int               `json:"failure_tasks"`
	SubmittedTasks  int               `json:"submitted_tasks"`
	SuspendingTasks int               `json:"suspending_tasks"`
}

type ListGroupResponse struct {
	Groups     []*GetGroupResponse          `json:"groups"`
	Pagination *inventory.PaginationResults `json:"pagination"`
}

type ListOAuthClientResponse struct {
	Clients    []GetOAuthClientResponse     `json:"clients"`
	Pagination *inventory.PaginationResults `json:"pagination"`
}

type GetOAuthClientResponse struct {
	*ent.OAuthClient
	IsSystem    bool `json:"is_system"`
	TotalGrants int  `json:"total_grants,omitempty"`
}

type HomepageSummary struct {
	MetricsSummary *MetricsSummary `json:"metrics_summary"`
	SiteURls       []string        `json:"site_urls"`
	Version        *Version        `json:"version"`
}

type MetricsSummary struct {
	Dates         []time.Time `json:"dates"`
	Files         []int       `json:"files"`
	Users         []int       `json:"users"`
	Shares        []int       `json:"shares"`
	FileTotal     int         `json:"file_total"`
	UserTotal     int         `json:"user_total"`
	ShareTotal    int         `json:"share_total"`
	EntitiesTotal int         `json:"entities_total"`
	GeneratedAt   time.Time   `json:"generated_at"`
}

type Version struct {
	Version string `json:"version"`
	Pro     bool   `json:"pro"`
	Commit  string `json:"commit"`
}

func init() {
	gob.Register(MetricsSummary{})
}
