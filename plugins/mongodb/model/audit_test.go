package model

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"
)

func TestAuditLine_Save(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	line := &AuditLine{Manager: "m", Action: "user.disable", Object: "user/u"}
	if err := line.Save(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, AuditCollection, "InsertOne", line)

	db.Coll(AuditCollection).Err = errBoom
	if err := line.Save(context.Background(), db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestAnonymizeAuditLines(t *testing.T) {
	t.Parallel()

	db := mock.NewDatabase("app")
	if err := AnonymizeAuditLines(context.Background(), "user/u", db); err != nil {
		t.Fatal(err)
	}
	checkCall(t, db, AuditCollection, "UpdateMany", bson.M{"object": "user/u"}, bson.M{"$unset": bson.M{"values": ""}})

	db.Coll(AuditCollection).Err = errBoom
	if err := AnonymizeAuditLines(context.Background(), "user/u", db); !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestGetAuditLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		manager, object string
		want            bson.M
	}{
		{"every line", "", "", bson.M{}},
		{"of a manager", "m", "", bson.M{"manager": "m"}},
		{"of an object", "", "user/u", bson.M{"object": "user/u"}},
		{"of a manager and an object", "m", "user/u", bson.M{"manager": "m", "object": "user/u"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := mock.NewDatabase("app")
			db.Coll(AuditCollection).Docs = []any{AuditLine{Action: "user.disable"}}

			lines, err := GetAuditLines(context.Background(), tt.manager, tt.object, 25, 100, db)
			if err != nil || len(lines) != 1 || lines[0].Action != "user.disable" {
				t.Fatalf("got %+v, %v", lines, err)
			}

			call := lastCall(db, AuditCollection)
			if !reflect.DeepEqual(call.Args[0], tt.want) {
				t.Errorf("selector = %v, want %v", call.Args[0], tt.want)
			}
			opts := mock.FindOptions(call.Opts)
			if *opts.Skip != 25 || *opts.Limit != 100 || !reflect.DeepEqual(opts.Sort, bson.D{{Key: "date", Value: -1}}) {
				t.Errorf("options = %+v", opts)
			}
		})
	}
}
