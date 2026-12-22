package mongodb

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cygy-solutions/ginamite/common/flags"
	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store/mock"
)

//nolint:paralleltest // changes log.Main, through Plugin.Command
func TestPlugin_Command(t *testing.T) {
	oldLog := log.Main
	t.Cleanup(func() { log.Main = oldLog })

	parse := func(t *testing.T, args ...string) (*Plugin, *flags.Flags) {
		t.Helper()

		p := NewPlugin()
		f := flags.NewFlags()
		if err := f.Parse(args, &bytes.Buffer{}, p.RegisterFlags); err != nil {
			t.Fatal(err)
		}

		return p, f
	}
	configuration := func(t *testing.T, content string) string {
		t.Helper()

		file := filepath.Join(t.TempDir(), "server.yaml")
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		return file
	}

	t.Run("nothing to do without a command", func(t *testing.T) {
		p, f := parse(t, "-api", "-name", "n")
		if handled, err := p.Command(t.Context(), f, &bytes.Buffer{}); handled || err != nil {
			t.Errorf("Command() = %v, %v", handled, err)
		}
	})

	failures := map[string]struct {
		args []string
		want string
	}{
		"unknown command":       {[]string{"-trim-identifiers", "now", "-name", "n", "-conf-server", "s"}, "must be 'count' or 'apply'"},
		"with a server":         {[]string{"-trim-identifiers", "count", "-worker", "-name", "n", "-conf-server", "s"}, "starts no server"},
		"option alone":          {[]string{"-api", "-trim-skip-conflicts", "-name", "n", "-conf-server", "s"}, "needs -trim-identifiers"},
		"without name":          {[]string{"-trim-identifiers", "count", "-conf-server", "s"}, "server name"},
		"without configuration": {[]string{"-trim-identifiers", "count", "-name", "n"}, "server configuration file"},
		"unreadable configuration": {
			[]string{"-trim-identifiers", "count", "-name", "n", "-conf-server", filepath.Join(t.TempDir(), "none.yaml")}, "none.yaml",
		},
		"another database": {
			[]string{"-trim-identifiers", "count", "-name", "n", "-conf-server", configuration(t, "database:\n  service: postgresql\n")}, "not mongodb",
		},
		"unreachable database": {
			[]string{"-trim-identifiers", "apply", "-name", "n", "-conf-server", configuration(t, "database:\n  service: mongodb\n  host: 127.0.0.1\n  port: 1\n  time_out: 1\n")}, "",
		},
	}
	for name, tt := range failures {
		t.Run(name, func(t *testing.T) {
			p, f := parse(t, tt.args...)
			handled, err := p.Command(t.Context(), f, &bytes.Buffer{})
			if !handled || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Command() = %v, %v, want the command handled with an error about %q", handled, err, tt.want)
			}
		})
	}
}

func TestTrimIdentifiers(t *testing.T) {
	t.Parallel()

	newDatabase := func(t *testing.T, usernames ...string) *mock.Database {
		t.Helper()

		db := mock.NewDatabase("app")
		for _, username := range usernames {
			db.Coll(model.UserCollection).Docs = append(db.Coll(model.UserCollection).Docs, bson.M{"_id": bson.NewObjectID(), "username": username})
		}

		return db
	}

	for _, tt := range []struct {
		name          string
		usernames     []string
		apply         bool
		skipConflicts bool
		wantErr       string
		want          []string
	}{
		{"dry run", []string{" bob"}, false, false, "", []string{
			"users: 1 documents with spaces around an identifier (1 usernames, 0 email addresses)",
			"disabledUsers: 0 documents",
			"0 conflicts, nothing written: run -trim-identifiers apply to trim",
		}},
		{"apply", []string{" bob", "carol "}, true, false, "", []string{"users: 2 documents", "2 documents trimmed"}},
		{"conflict", []string{" bob", "bob"}, true, false, "1 conflicts, nothing trimmed", []string{"conflict: username of users/"}},
		{"dry run without the conflicts", []string{" bob", "bob", "carol "}, false, true, "", []string{
			"conflict: username of users/",
			"\nleft: username of users/",
			"\n1 identifiers left in 1 documents\n1 documents to trim\n" +
				"1 conflicts, nothing written: run -trim-identifiers apply -trim-skip-conflicts to trim\n",
		}},
		{"apply without the conflicts", []string{" bob", "bob", "carol "}, true, true, "", []string{
			"\nleft: username of users/",
			"\n1 identifiers left in 1 documents\n1 documents trimmed\n",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			err := trimIdentifiers(t.Context(), newDatabase(t, tt.usernames...), tt.apply, tt.skipConflicts, &out)
			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("trimIdentifiers() = %v, want an error %q", err, tt.wantErr)
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output = %q, want %q", out.String(), want)
				}
			}
		})
	}

	t.Run("error", func(t *testing.T) {
		t.Parallel()

		errBoom := errors.New("boom")
		db := newDatabase(t, " bob")
		db.Coll(model.UserCollection).Errs = map[string]error{"UpdateMany": errBoom}

		var out bytes.Buffer
		if err := trimIdentifiers(t.Context(), db, true, false, &out); !errors.Is(err, errBoom) || !strings.Contains(out.String(), "0 documents trimmed before the error") {
			t.Errorf("trimIdentifiers() = %v, output = %q", err, out.String())
		}
	})
}
