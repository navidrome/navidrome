package nativeapi

import (
	"cmp"
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/utils/slice"
)

// putItem handles a PUT that writes only the JSON fields of T found in the body.
func putItem[T any](repo rest.Repository[T]) http.HandlerFunc {
	persistable, ok := repo.(rest.Persistable[T])
	if !ok {
		return rest.Put(repo)
	}
	return rest.Put[T](sentFieldsRepository[T]{repo, persistable, jsonFields[T]()})
}

type sentFieldsRepository[T any] struct {
	rest.Repository[T]
	rest.Persistable[T]
	fields []string
}

// Update drops keys that the JSON decoder ignored: a repository could take them as column names, and blank the column.
func (r sentFieldsRepository[T]) Update(ctx context.Context, id string, entity T, keys ...string) error {
	sent := slice.Filter(r.fields, func(field string) bool {
		return slices.ContainsFunc(keys, func(key string) bool { return strings.EqualFold(key, field) })
	})
	// Repositories take no fields as all of them. The id never changes, and Update still checks permissions.
	if len(sent) == 0 {
		sent = []string{"id"}
	}
	return r.Persistable.Update(ctx, id, entity, sent...)
}

func jsonFields[T any]() []string {
	var fields []string
	for _, f := range reflect.VisibleFields(reflect.TypeFor[T]()) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "-" {
			fields = append(fields, cmp.Or(name, f.Name))
		}
	}
	return fields
}
