// Package migrationcompat holds, under one directory per tanGO version, the
// migration files that version's own `tango makemigrations` wrote, and lists
// them for the Generated-file contract tests. See README.md.
package migrationcompat

import (
	"github.com/angvp/tango/internal/migrationcompat/unreleased/migrations"
	v001 "github.com/angvp/tango/internal/migrationcompat/v0_0_1/migrations"
	v002 "github.com/angvp/tango/internal/migrationcompat/v0_0_2/migrations"
	v0100 "github.com/angvp/tango/internal/migrationcompat/v0_10_0/migrations"
	v0110 "github.com/angvp/tango/internal/migrationcompat/v0_11_0/migrations"
	v0111 "github.com/angvp/tango/internal/migrationcompat/v0_11_1/migrations"
	v0120 "github.com/angvp/tango/internal/migrationcompat/v0_12_0/migrations"
	v0121 "github.com/angvp/tango/internal/migrationcompat/v0_12_1/migrations"
	v0122 "github.com/angvp/tango/internal/migrationcompat/v0_12_2/migrations"
	v0130 "github.com/angvp/tango/internal/migrationcompat/v0_13_0/migrations"
	v0131 "github.com/angvp/tango/internal/migrationcompat/v0_13_1/migrations"
	v0140 "github.com/angvp/tango/internal/migrationcompat/v0_14_0/migrations"
	v0150 "github.com/angvp/tango/internal/migrationcompat/v0_15_0/migrations"
	v0160 "github.com/angvp/tango/internal/migrationcompat/v0_16_0/migrations"
	v010 "github.com/angvp/tango/internal/migrationcompat/v0_1_0/migrations"
	v020 "github.com/angvp/tango/internal/migrationcompat/v0_2_0/migrations"
	v030 "github.com/angvp/tango/internal/migrationcompat/v0_3_0/migrations"
	v031 "github.com/angvp/tango/internal/migrationcompat/v0_3_1/migrations"
	v040 "github.com/angvp/tango/internal/migrationcompat/v0_4_0/migrations"
	v050 "github.com/angvp/tango/internal/migrationcompat/v0_5_0/migrations"
	v060 "github.com/angvp/tango/internal/migrationcompat/v0_6_0/migrations"
	v070 "github.com/angvp/tango/internal/migrationcompat/v0_7_0/migrations"
	v080 "github.com/angvp/tango/internal/migrationcompat/v0_8_0/migrations"
	v081 "github.com/angvp/tango/internal/migrationcompat/v0_8_1/migrations"
	v090 "github.com/angvp/tango/internal/migrationcompat/v0_9_0/migrations"
	"github.com/angvp/tango/migration"
)

// Generator is one generator's fixtures.
type Generator struct {
	Dir        string                // the fixture directory, beside this file
	Migrations []migration.Migration // what its migration files compile to
}

// Generators is every fixture directory. Add a release's here when
// generate.sh adds it.
var Generators = []Generator{
	{Dir: "v0_0_1", Migrations: v001.Migrations},
	{Dir: "v0_0_2", Migrations: v002.Migrations},
	{Dir: "v0_1_0", Migrations: v010.Migrations},
	{Dir: "v0_2_0", Migrations: v020.Migrations},
	{Dir: "v0_3_0", Migrations: v030.Migrations},
	{Dir: "v0_3_1", Migrations: v031.Migrations},
	{Dir: "v0_4_0", Migrations: v040.Migrations},
	{Dir: "v0_5_0", Migrations: v050.Migrations},
	{Dir: "v0_6_0", Migrations: v060.Migrations},
	{Dir: "v0_7_0", Migrations: v070.Migrations},
	{Dir: "v0_8_0", Migrations: v080.Migrations},
	{Dir: "v0_8_1", Migrations: v081.Migrations},
	{Dir: "v0_9_0", Migrations: v090.Migrations},
	{Dir: "v0_10_0", Migrations: v0100.Migrations},
	{Dir: "v0_11_0", Migrations: v0110.Migrations},
	{Dir: "v0_11_1", Migrations: v0111.Migrations},
	{Dir: "v0_12_0", Migrations: v0120.Migrations},
	{Dir: "v0_12_1", Migrations: v0121.Migrations},
	{Dir: "v0_12_2", Migrations: v0122.Migrations},
	{Dir: "v0_13_0", Migrations: v0130.Migrations},
	{Dir: "v0_13_1", Migrations: v0131.Migrations},
	{Dir: "v0_14_0", Migrations: v0140.Migrations},
	{Dir: "v0_15_0", Migrations: v0150.Migrations},
	{Dir: "v0_16_0", Migrations: v0160.Migrations},
	{Dir: "unreleased", Migrations: migrations.Migrations},
}
