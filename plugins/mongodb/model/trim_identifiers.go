package model

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The fields holding the identifiers of an account: the login, the forgot password and the resend look them up.
const (
	usernameField = "username"
	emailField    = "privateInfos.email"
)

// TrimCount is the count of the documents of a collection with spaces around an identifier.
type TrimCount struct {
	Collection string
	Documents  int // the documents with spaces around the username or the email address
	Usernames  int
	Emails     int
}

// TrimReport is the report of TrimIdentifiers.
type TrimReport struct {
	// Counts are the counts of the collections of the users and of the disabled users.
	Counts []TrimCount

	// Conflicts are the identifiers that can not be trimmed, as "<field> of <collection>/<id>, ...": an identifier
	// made only of spaces, or equal once trimmed to the one of another account. TrimIdentifiers writes nothing while
	// there is one.
	Conflicts []string

	// Trimmed is the count of the documents trimmed: 0 for a dry run, or with conflicts for TrimIdentifiers.
	Trimmed int64

	// ToTrim is the count of the documents with an identifier to trim, and Left are the identifiers left with their
	// spaces because of a conflict. Only TrimIdentifiersWithoutConflict sets them.
	ToTrim int
	Left   []LeftIdentifier
}

// LeftIdentifier is an identifier left with its spaces by TrimIdentifiersWithoutConflict.
type LeftIdentifier struct {
	Field    string
	Document string // "<collection>/<id>"
}

// LeftDocuments returns the count of the documents holding the identifiers left.
func (r TrimReport) LeftDocuments() int {
	documents := map[string]bool{}
	for _, left := range r.Left {
		documents[left.Document] = true
	}

	return len(documents)
}

// accountIdentifiers holds the identifiers of a document of the users or of the disabled users.
type accountIdentifiers struct {
	ID           bson.ObjectID `bson:"_id"`
	Username     string        `bson:"username"`
	PrivateInfos struct {
		Email string `bson:"email"`
	} `bson:"privateInfos"`
}

// values returns the identifiers by field.
func (a accountIdentifiers) values() map[string]string {
	return map[string]string{usernameField: a.Username, emailField: a.PrivateInfos.Email}
}

// paddedAccount is a document with spaces around an identifier, and its collection.
type paddedAccount struct {
	collection string
	account    accountIdentifiers
}

// reference returns the reference of the document in the report: "<collection>/<id>".
func (p paddedAccount) reference() string {
	return p.collection + "/" + p.account.ID.Hex()
}

// trimUpdate is the update of a padded document.
type trimUpdate struct {
	paddedAccount
	selector bson.M // the ID, and the values read of the identifiers to trim
	set      bson.M // the trimmed values, by field
}

// TrimIdentifiers counts the users and the disabled users with spaces around their username or email address, and
// trims them if apply is set and no trimmed identifier conflicts with another one. The usernames are unique across the
// users and the disabled users, and so are the email addresses: a conflict is a value made only of spaces, or one
// equal once trimmed to the value of another document, case and accents ignored as by the collation of the
// collections. It writes nothing otherwise, so it can run again: a document
// already trimmed is not counted. The spaces are the ones of strings.TrimSpace, as at the registration.
func TrimIdentifiers(ctx context.Context, db store.Database, apply bool) (TrimReport, error) {
	return trimIdentifiers(ctx, db, apply, false)
}

// TrimIdentifiersWithoutConflict is TrimIdentifiers, but a conflict does not refuse the whole migration: each
// identifier in conflict is left as it is stored, and every other one is trimmed, the other identifier of the same
// document included. No winner is chosen between identifiers equal once trimmed: all the ones with spaces are left. A
// username equal once trimmed to the email address of another account is left too, and is not in the conflicts.
func TrimIdentifiersWithoutConflict(ctx context.Context, db store.Database, apply bool) (TrimReport, error) {
	return trimIdentifiers(ctx, db, apply, true)
}

func trimIdentifiers(ctx context.Context, db store.Database, apply, skipConflicts bool) (TrimReport, error) {
	var report TrimReport
	var padded []paddedAccount
	// The values are compared as the collections do, with the collation fr of strength 1 (see CreateAllCollections):
	// the case and the accents are ignored.
	collator := collate.New(language.French, collate.Loose)
	var buffer collate.Buffer
	key := func(value string) string {
		defer buffer.Reset()
		return string(collator.KeyFromString(&buffer, value))
	}
	// The documents holding each trimmed value of a field, by its collation key, as "<collection>/<id>".
	owners := map[string]map[string][]string{usernameField: {}, emailField: {}}
	// The collation keys of the trimmed values of the padded documents, by field.
	conflicting := map[string]map[string]bool{usernameField: {}, emailField: {}}
	var spacesOnly []string

	for _, collection := range []string{UserCollection, DisabledUserCollection} {
		var accounts []accountIdentifiers
		if err := document.GetDocumentsBySelectorWithFields(ctx, &accounts, collection, bson.M{}, bson.M{usernameField: 1, emailField: 1}, db); err != nil {
			return report, err
		}

		count := TrimCount{Collection: collection}
		for _, account := range accounts {
			reference := collection + "/" + account.ID.Hex()
			isPadded := false
			for field, value := range account.values() {
				trimmed := strings.TrimSpace(value)
				if trimmed != "" {
					owners[field][key(trimmed)] = append(owners[field][key(trimmed)], reference)
				}
				if trimmed == value {
					continue
				}

				isPadded = true
				if field == usernameField {
					count.Usernames++
				} else {
					count.Emails++
				}
				if trimmed == "" {
					spacesOnly = append(spacesOnly, fmt.Sprintf("%s of %s: only spaces", field, reference))
				} else {
					conflicting[field][key(trimmed)] = true
				}
			}
			if isPadded {
				count.Documents++
				padded = append(padded, paddedAccount{collection, account})
			}
		}
		report.Counts = append(report.Counts, count)
	}

	report.Conflicts = spacesOnly
	for _, field := range []string{usernameField, emailField} {
		for value := range conflicting[field] {
			if references := owners[field][value]; len(references) > 1 {
				report.Conflicts = append(report.Conflicts, fmt.Sprintf("%s of %s: equal once trimmed", field, strings.Join(references, ", ")))
			}
		}
	}
	slices.Sort(report.Conflicts)

	if !skipConflicts && len(report.Conflicts) > 0 {
		return report, nil
	}

	mustLeave := func(field, trimmed string, p paddedAccount) bool {
		if trimmed == "" || len(owners[field][key(trimmed)]) > 1 {
			return true
		}

		// No username is written with the email address of another account.
		return skipConflicts && field == usernameField &&
			slices.ContainsFunc(owners[emailField][key(trimmed)], func(owner string) bool { return owner != p.reference() })
	}

	var updates []trimUpdate
	for _, p := range padded {
		// The document is trimmed only if its identifiers did not change since they were read.
		update := trimUpdate{paddedAccount: p, selector: bson.M{"_id": p.account.ID}, set: bson.M{}}
		for field, value := range p.account.values() {
			trimmed := strings.TrimSpace(value)
			switch {
			case trimmed == value:
			case mustLeave(field, trimmed, p):
				report.leave(field, p)
			default:
				update.selector[field] = value
				update.set[field] = trimmed
			}
		}
		if len(update.set) > 0 {
			updates = append(updates, update)
		}
	}
	if skipConflicts {
		report.ToTrim = len(updates)
		slices.SortFunc(report.Left, func(a, b LeftIdentifier) int {
			return cmp.Or(cmp.Compare(a.Field, b.Field), cmp.Compare(a.Document, b.Document))
		})
	}

	if !apply {
		return report, nil
	}

	for _, update := range updates {
		if skipConflicts {
			if err := report.leaveTaken(ctx, update, db); err != nil {
				return report, err
			}
			if len(update.set) == 0 {
				continue
			}
		}

		matched, err := document.UpdateDocumentsBySelector(ctx, update.collection, update.selector, bson.M{"$set": update.set}, db)
		if err != nil {
			return report, err
		}
		report.Trimmed += matched
	}

	return report, nil
}

// leave adds the identifier of the document to the ones left with their spaces.
func (r *TrimReport) leave(field string, p paddedAccount) {
	r.Left = append(r.Left, LeftIdentifier{Field: field, Document: p.reference()})
}

// leaveTaken removes from the update the values that another account holds in the database, and leaves them: an account
// can take one after the read, and the database decides which values are equal, with the collation of its collections.
// A username is looked up in the email addresses too.
func (r *TrimReport) leaveTaken(ctx context.Context, update trimUpdate, db store.Database) error {
	for field, value := range update.set {
		held := []bson.M{{field: value}}
		if field == usernameField {
			held = append(held, bson.M{emailField: value})
		}
		selector := bson.M{"$or": held, "_id": bson.M{"$ne": update.account.ID}}

		for _, collection := range []string{UserCollection, DisabledUserCollection} {
			count, err := document.CountBySelector(ctx, collection, selector, db)
			if err != nil {
				return err
			}
			if count > 0 {
				delete(update.set, field)
				r.leave(field, update.paddedAccount)
				break
			}
		}
	}

	return nil
}
