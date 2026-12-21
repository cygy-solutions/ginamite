package model

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/bson"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/document"
	"github.com/cygy-solutions/ginamite/plugins/mongodb/mongo/store"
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
	// made only of spaces, or equal once trimmed to the one of another account. Nothing is written while there is one.
	Conflicts []string

	// Trimmed is the count of the documents trimmed: 0 for a dry run or with conflicts.
	Trimmed int64
}

// accountIdentifiers holds the identifiers of a document of the users or of the disabled users.
type accountIdentifiers struct {
	ID           bson.ObjectID `bson:"_id"`
	Username     string        `bson:"username"`
	PrivateInfos struct {
		Email string `bson:"email"`
	} `bson:"privateInfos"`
}

// paddedAccount is a document with spaces around an identifier, and its collection.
type paddedAccount struct {
	collection string
	account    accountIdentifiers
}

// TrimIdentifiers counts the users and the disabled users with spaces around their username or email address, and
// trims them if apply is set and no trimmed identifier conflicts with another one. The usernames are unique across the
// users and the disabled users, and so are the email addresses: a conflict is a value made only of spaces, or one
// equal once trimmed to the value of another document. It writes nothing otherwise, so it can run again: a document
// already trimmed is not counted. The spaces are the ones of strings.TrimSpace, as at the registration.
func TrimIdentifiers(ctx context.Context, db store.Database, apply bool) (TrimReport, error) {
	var report TrimReport
	var padded []paddedAccount
	// The documents holding each trimmed value of a field, as "<collection>/<id>".
	owners := map[string]map[string][]string{usernameField: {}, emailField: {}}
	// The trimmed values of the padded documents, by field.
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
			for field, value := range map[string]string{usernameField: account.Username, emailField: account.PrivateInfos.Email} {
				trimmed := strings.TrimSpace(value)
				if trimmed != "" {
					owners[field][trimmed] = append(owners[field][trimmed], reference)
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
					conflicting[field][trimmed] = true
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

	if !apply || len(report.Conflicts) > 0 {
		return report, nil
	}

	for _, p := range padded {
		// The document is trimmed only if its identifiers did not change since they were read.
		selector := bson.M{"_id": p.account.ID}
		set := bson.M{}
		for field, value := range map[string]string{usernameField: p.account.Username, emailField: p.account.PrivateInfos.Email} {
			if trimmed := strings.TrimSpace(value); trimmed != value {
				selector[field] = value
				set[field] = trimmed
			}
		}

		matched, err := document.UpdateDocumentsBySelector(ctx, p.collection, selector, bson.M{"$set": set}, db)
		if err != nil {
			return report, err
		}
		report.Trimmed += matched
	}

	return report, nil
}
