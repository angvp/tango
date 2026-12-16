package migrations

import "github.com/angvp/tango/migration"

// tango:migration-json [{"app":"posts","name":"0006_post_lifecycle","up":[{"kind":"AlterColumnDefault","table":"post","column":"created_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""},"defaultKind":"now"},{"kind":"AddColumnV2","table":"post","def":{"Name":"updated_at","Type":"timestamp","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":"","DefaultKind":"now"}},{"kind":"AddColumn","table":"post","def":{"Name":"deleted_at","Type":"timestamp","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}}],"down":[{"kind":"DropColumn","table":"post","column":"deleted_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}},{"kind":"DropColumn","table":"post","column":"updated_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}},{"kind":"AlterColumnDefault","table":"post","column":"created_at","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}}],"reversible":true}]
var M0006PostLifecycle = []migration.Migration{
	{App: "posts", Name: "0006_post_lifecycle", Reversible: true,
		Up: []migration.Step{
			migration.AlterColumnDefault{Table: "post", Column: "created_at", DefaultKind: "now", DefaultValue: ""},
			migration.AddColumn{Table: "post", Column: migration.Column{Name: "updated_at", Type: "timestamp", PrimaryKey: false, Unique: false, Indexed: false, DefaultKind: "now", DefaultValue: ""}},
			migration.AddColumn{Table: "post", Column: migration.Column{Name: "deleted_at", Type: "timestamp", PrimaryKey: false, Unique: false, Indexed: false}},
		},
		Down: []migration.Step{
			migration.DropColumn{Table: "post", Column: "deleted_at"},
			migration.DropColumn{Table: "post", Column: "updated_at"},
			migration.AlterColumnDefault{Table: "post", Column: "created_at"},
		},
	},
}
