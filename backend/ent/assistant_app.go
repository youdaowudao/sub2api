package ent

import (
	"context"
	"fmt"

	"entgo.io/ent/dialect/sql/sqlgraph"
	"entgo.io/ent/schema/field"
)

// SaveForAssistant extends the normal creation spec like the site's other
// migration-managed columns. The purpose must be committed by the same INSERT.
// Hooks, defaults, validation and group binding still run on the usual path.
func (c *APIKeyCreate) SaveForAssistant(ctx context.Context, app string) (*APIKey, error) {
	if app == "" {
		return c.Save(ctx)
	}
	if err := c.defaults(); err != nil {
		return nil, err
	}
	return withHooks(ctx, func(ctx context.Context) (*APIKey, error) {
		if err := c.check(); err != nil {
			return nil, err
		}
		node, spec := c.createSpec()
		spec.SetField("assistant_app", field.TypeString, app)
		if err := sqlgraph.CreateNode(ctx, c.driver, spec); err != nil {
			if sqlgraph.IsConstraintError(err) {
				err = &ConstraintError{msg: err.Error(), wrap: err}
			}
			return nil, err
		}
		id, ok := spec.ID.Value.(int64)
		if !ok {
			return nil, fmt.Errorf("unexpected assistant key ID type %T", spec.ID.Value)
		}
		node.ID = id
		c.mutation.id = &node.ID
		c.mutation.done = true
		return node, nil
	}, c.mutation, c.hooks)
}
