package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

// Instance holds durable configuration only. Running processes and terminal
// offsets are valid in one server lifetime and are never loaded from SQLite.
type Instance struct{ ent.Schema }

func (Instance) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable().NotEmpty(),
		field.String("name").Unique().NotEmpty().MaxLen(128),
		field.Int("memory_mib").Min(256).Max(2048),
		field.Bool("network").Default(false),
		field.Bool("autostart").Default(false),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}
