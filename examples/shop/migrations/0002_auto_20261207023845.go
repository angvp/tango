package migrations

import "github.com/angvp/tango/migration"

// tango:migration-json [{"app":"catalog","name":"0002_auto_20261207023845","up":[{"kind":"CreateTableDecimal","table":"product","columns":[{"Name":"id","Type":"integer","PrimaryKey":true,"Unique":false,"Indexed":false,"References":"","Default":""},{"Name":"name","Type":"varchar","Length":120,"PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":"","NotNull":true},{"Name":"price","Type":"decimal","Precision":10,"Scale":2,"PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":"","NotNull":true,"DefaultKind":"integer","DefaultValue":"0"},{"Name":"currency","Type":"varchar","Length":3,"PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":"","NotNull":true,"DefaultKind":"string","DefaultValue":"CAD"},{"Name":"created_at","Type":"timestamp","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":"","DefaultKind":"now"},{"Name":"updated_at","Type":"timestamp","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":"","DefaultKind":"now"},{"Name":"deleted_at","Type":"timestamp","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}],"def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}}],"down":[{"kind":"DropTable","table":"product","def":{"Name":"","Type":"","PrimaryKey":false,"Unique":false,"Indexed":false,"References":"","Default":""}}],"reversible":true}]
var M0002Auto20261207023845 = []migration.Migration{
	{App: "catalog", Name: "0002_auto_20261207023845", Reversible: true,
		Up: []migration.Step{
			migration.CreateTable{Table: "product", Columns: []migration.Column{{Name: "id", Type: "integer", PrimaryKey: true, Unique: false, Indexed: false}, {Name: "name", Type: "varchar", Length: 120, PrimaryKey: false, Unique: false, Indexed: false, NotNull: true}, {Name: "price", Type: "decimal", PrimaryKey: false, Unique: false, Indexed: false, Precision: 10, Scale: 2, NotNull: true, DefaultKind: "integer", DefaultValue: "0"}, {Name: "currency", Type: "varchar", Length: 3, PrimaryKey: false, Unique: false, Indexed: false, NotNull: true, DefaultKind: "string", DefaultValue: "CAD"}, {Name: "created_at", Type: "timestamp", PrimaryKey: false, Unique: false, Indexed: false, DefaultKind: "now", DefaultValue: ""}, {Name: "updated_at", Type: "timestamp", PrimaryKey: false, Unique: false, Indexed: false, DefaultKind: "now", DefaultValue: ""}, {Name: "deleted_at", Type: "timestamp", PrimaryKey: false, Unique: false, Indexed: false}}},
		},
		Down: []migration.Step{
			migration.DropTable{Table: "product"},
		},
	},
}
