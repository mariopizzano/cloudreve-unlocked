package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

// EntityReplica stores one physical redundant copy of an entity on another
// storage policy. The logical entity still owns the primary copy; replicas are
// tracked separately so quota accounting and version history stay unchanged.
type EntityReplica struct {
	ent.Schema
}

// Fields of the EntityReplica.
func (EntityReplica) Fields() []ent.Field {
	return []ent.Field{
		field.Int("entity_id"),
		field.Int("storage_policy_id"),
		field.Text("source"),
		field.Int64("size"),
		field.JSON("props", &types.EntityProps{}).Optional(),
		field.Int("status").Default(0),
		field.Int("attempts").Default(0),
		field.String("last_error").Optional(),
		field.Time("verified_at").Optional().Nillable(),
	}
}

// Edges of the EntityReplica.
func (EntityReplica) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("entity", Entity.Type).
			Ref("replicas").
			Field("entity_id").
			Unique().
			Required(),
		edge.From("storage_policy", StoragePolicy.Type).
			Ref("entity_replicas").
			Field("storage_policy_id").
			Unique().
			Required(),
	}
}

// Indexes of the EntityReplica.
func (EntityReplica) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("entity_id", "storage_policy_id").Unique(),
		index.Fields("storage_policy_id"),
	}
}

func (EntityReplica) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
