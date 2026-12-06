package migrations

import "github.com/angvp/tango/migration"

// tango:migration-json [{"app":"documents","name":"0005_auto_20261206163048","up":[{"kind":"AlterColumnDefault","table":"document","column":"created_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""},"defaultKind":"now"}],"down":[{"kind":"AlterColumnDefault","table":"document","column":"created_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}}],"reversible":true}]
var M0005Auto20261206163048 = []migration.Migration{
	{App: "documents", Name: "0005_auto_20261206163048", Reversible: true,
		Up: []migration.Step{
			migration.AlterColumnDefault{Table: "document", Column: "created_at", DefaultKind: "now", DefaultValue: ""},
		},
		Down: []migration.Step{
			migration.AlterColumnDefault{Table: "document", Column: "created_at"},
		},
	},
}
