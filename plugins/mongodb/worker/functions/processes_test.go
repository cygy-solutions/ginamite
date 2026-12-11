package functions

import (
	"context"
	"testing"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
)

func TestRemoveUndatedProcesses(t *testing.T) {
	t.Parallel()

	fns, db := withMainSession(t)
	fns.RemoveUndatedProcesses(context.Background())

	for _, collection := range []string{model.UpdatePropertyProcessCollection, model.ForgotPasswordProcessCollection} {
		call := db.Coll(collection).LastCall()
		if call.Method != "DeleteMany" {
			t.Fatalf("%s: call = %+v, want DeleteMany", collection, call)
		}
		if selector, ok := call.Args[0].(bson.M); !ok || selector["createdAt"].(bson.M)["$exists"] != false {
			t.Errorf("%s: selector = %+v", collection, call.Args[0])
		}
	}
}
