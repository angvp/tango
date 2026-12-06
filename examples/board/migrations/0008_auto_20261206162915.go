package migrations

import "github.com/angvp/tango/migration"

// tango:migration-json [{"app":"posts","name":"0008_auto_20261206162915","up":[{"kind":"AlterColumnDefault","table":"post","column":"created_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""},"defaultKind":"now"},{"kind":"AlterColumnDefault","table":"comment","column":"created_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""},"defaultKind":"now"}],"down":[{"kind":"AlterColumnDefault","table":"comment","column":"created_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}},{"kind":"AlterColumnDefault","table":"post","column":"created_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}}],"reversible":true}]
var M0008Auto20261206162915 = []migration.Migration{
	{App: "posts", Name: "0008_auto_20261206162915", Reversible: true,
		Up: []migration.Step{
			migration.AlterColumnDefault{Table: "post", Column: "created_at", DefaultKind: "now", DefaultValue: ""},
			migration.AlterColumnDefault{Table: "comment", Column: "created_at", DefaultKind: "now", DefaultValue: ""},
		},
		Down: []migration.Step{
			migration.AlterColumnDefault{Table: "comment", Column: "created_at"},
			migration.AlterColumnDefault{Table: "post", Column: "created_at"},
		},
	},
}
