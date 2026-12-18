#!/bin/sh
# Runs the tests of every example whose tests open their database through
# testdb, on the database TANGO_TEST_DSN names (SQLite when empty);
# examples_dialect_test.go fails when one is missing from the list. The
# examples are their own Go modules, so neither `go test ./...` nor
# scripts/dialect-packages.sh reaches them; the root package's
# TestExamplesAreIndependentModulesThatCompile runs every example, but that
# package is sqlite-only in scripts/dialect-manifest.txt. This script is what
# puts these examples on the PostgreSQL and MySQL legs of scripts/check.sh and
# CI. On SQLite they run twice (here and in the root package), which costs a
# few seconds.
set -eu
cd "$(dirname "$0")/.."

# Only the DSN's scheme is printed: the rest can carry credentials.
dialect=${TANGO_TEST_DSN%%://*}
# Every example whose tests open their database through testdb.
examples="
	examples/accounts-mail
	examples/api-with-admin
	examples/board
	examples/existing-postgres
	examples/notes-starter
	examples/realtime-chat
	examples/reusable-greetings-host
	examples/shop
	examples/spa-accounts
	examples/uploads
"
for example in $examples; do
	echo "go test $example (${dialect:-sqlite})"
	(cd "$example" && go test -count=1 ./...)
done
