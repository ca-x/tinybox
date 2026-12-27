package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

// Workspace stores preferences for this installation, not host credentials.
type Workspace struct{ ent.Schema }

func (Workspace) Fields() []ent.Field {
	return []ent.Field{
		field.Int("id").Immutable(),
		field.Int("revision").Default(1),
		field.Int("budget_mib").Min(256).Max(65536),
		field.Int("memory_mib").Min(256).Max(2048),
		field.String("image").Default("alpine"),
		field.String("hub_mirror").Default(""),
		field.Bool("network").Default(false),
		field.Bool("autostart").Default(false),
		field.Bool("disable_exchange").Default(false),
	}
}
