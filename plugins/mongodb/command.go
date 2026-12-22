package mongodb

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/cygy-solutions/ginamite"
	"github.com/cygy-solutions/ginamite/common/config"
	"github.com/cygy-solutions/ginamite/common/config/environment"
	"github.com/cygy-solutions/ginamite/common/flags"
	"github.com/cygy-solutions/ginamite/common/log"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/model"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
)

// The values of the argument -trim-identifiers.
const (
	TrimCount = "count" // counts the identifiers to trim and the conflicts, and writes nothing
	TrimApply = "apply" // trims the identifiers, if there is no conflict
)

var _ ginamite.Commander = (*Plugin)(nil)

// RegisterFlags adds the flags of the migration trimming the identifiers of the accounts: -trim-identifiers and
// -trim-skip-conflicts. It makes the plugin a ginamite.Commander.
func (p *Plugin) RegisterFlags(set *flag.FlagSet) {
	set.StringVar(&p.trimIdentifiers, "trim-identifiers", "", fmt.Sprintf("Trim the spaces around the usernames and the email addresses of the accounts (%s or %s), instead of starting a server. Needs -name and -conf-server.", TrimCount, TrimApply))
	set.BoolVar(&p.trimSkipConflicts, "trim-skip-conflicts", false, "With -trim-identifiers: leave each username or email address in conflict as it is stored, and trim the others, instead of refusing them all.")
}

// Command counts or trims the identifiers of the accounts stored with spaces around them, see model.TrimIdentifiers,
// and writes the report to out, if the arguments ask for it with -trim-identifiers. No server is started: it only needs
// the configuration of the server and its MongoDB database. It returns an error if the arguments are invalid, or if
// -trim-identifiers apply finds a conflict without -trim-skip-conflicts. It makes the plugin a ginamite.Commander.
func (p *Plugin) Command(ctx context.Context, f *flags.Flags, out io.Writer) (handled bool, err error) {
	if p.trimIdentifiers == "" {
		if p.trimSkipConflicts {
			return true, errors.New("the option -trim-skip-conflicts needs -trim-identifiers: show the help to learn more about")
		}

		return false, nil
	}

	if err := validateTrimIdentifiers(p.trimIdentifiers, f); err != nil {
		return true, err
	}

	log.Initialize(f.ServerName, f.Environment == environment.Production)

	configuration := config.NewConfiguration()
	if err := configuration.Initialize(f.ServerConfigurationFile, f.Environment, f.Version); err != nil {
		return true, err
	}

	if configuration.Database.Service != Service {
		return true, errors.New("the database service of the configuration is not mongodb")
	}

	// The connection has its own timeout, as for a server: Connect and Close take no context.
	if err := p.Connect(configuration); err != nil { //nolint:contextcheck // see above
		return true, err
	}
	defer p.Close() //nolint:contextcheck // see above

	return true, trimIdentifiers(ctx, p.database(), p.trimIdentifiers == TrimApply, p.trimSkipConflicts, out)
}

// validateTrimIdentifiers checks the arguments of the migration trimming the identifiers.
func validateTrimIdentifiers(command string, f *flags.Flags) error {
	switch {
	case command != TrimCount && command != TrimApply:
		return fmt.Errorf("the command -trim-identifiers must be '%s' or '%s': show the help to learn more about", TrimCount, TrimApply)
	case f.IsAPIServer || f.IsWorkerServer || f.IsWebServer:
		return errors.New("the command -trim-identifiers starts no server: do not use -api, -worker nor -web")
	case len(f.ServerName) == 0:
		return errors.New("a server name must be defined: show the help to learn more about")
	case len(f.ServerConfigurationFile) == 0:
		return errors.New("a path to the server configuration file must be defined: show the help to learn more about")
	}

	return nil
}

// trimIdentifiers counts, or trims if apply, the identifiers of the accounts of the database, and writes the report
// to out. It returns an error if apply finds a conflict without skipConflicts, which leaves the identifiers in conflict
// and trims the others. The lines are read by scripts: keep them stable.
func trimIdentifiers(ctx context.Context, db store.Database, apply, skipConflicts bool, out io.Writer) error {
	trim, applyArguments := model.TrimIdentifiers, TrimApply
	if skipConflicts {
		trim, applyArguments = model.TrimIdentifiersWithoutConflict, TrimApply+" -trim-skip-conflicts"
	}

	report, err := trim(ctx, db, apply)
	for _, count := range report.Counts {
		_, _ = fmt.Fprintf(out, "%s: %d documents with spaces around an identifier (%d usernames, %d email addresses)\n",
			count.Collection, count.Documents, count.Usernames, count.Emails)
	}
	for _, conflict := range report.Conflicts {
		_, _ = fmt.Fprintf(out, "conflict: %s\n", conflict)
	}
	for _, left := range report.Left {
		_, _ = fmt.Fprintf(out, "left: %s of %s\n", left.Field, left.Document)
	}
	if skipConflicts && err == nil {
		_, _ = fmt.Fprintf(out, "%d identifiers left in %d documents\n", len(report.Left), report.LeftDocuments())
	}

	switch {
	case err != nil:
		_, _ = fmt.Fprintf(out, "%d documents trimmed before the error\n", report.Trimmed)
		return err
	case !apply:
		if skipConflicts {
			_, _ = fmt.Fprintf(out, "%d documents to trim\n", report.ToTrim)
		}
		_, _ = fmt.Fprintf(out, "%d conflicts, nothing written: run -trim-identifiers %s to trim\n", len(report.Conflicts), applyArguments)
		return nil
	case len(report.Conflicts) > 0 && !skipConflicts:
		return fmt.Errorf("%d conflicts, nothing trimmed: fix them by hand, then run again", len(report.Conflicts))
	default:
		_, _ = fmt.Fprintf(out, "%d documents trimmed\n", report.Trimmed)
		return nil
	}
}
