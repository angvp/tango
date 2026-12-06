package model

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLifecycleTagsSetFieldMeta(t *testing.T) {
	type Post struct {
		ID        int       `tango:"pk"`
		CreatedAt time.Time `tango:"created"`
		UpdatedAt time.Time `tango:"updated,index"`
		DeletedAt time.Time `tango:"deleted"`
		Title     string
	}

	registry := NewRegistry()
	if err := registry.Register(Post{}); err != nil {
		t.Fatalf("Register error = %v", err)
	}
	meta, _ := registry.Get("Post")

	flags := map[string][3]bool{}
	for _, field := range meta.Fields {
		flags[field.Name] = [3]bool{field.Created, field.Updated, field.Deleted}
	}
	want := map[string][3]bool{
		"ID":        {false, false, false},
		"CreatedAt": {true, false, false},
		"UpdatedAt": {false, true, false},
		"DeletedAt": {false, false, true},
		"Title":     {false, false, false},
	}
	for name, w := range want {
		if flags[name] != w {
			t.Errorf("%s flags = %v, want %v", name, flags[name], w)
		}
	}
	for _, field := range meta.Fields {
		if field.Name == "UpdatedAt" && !field.Indexed {
			t.Error("UpdatedAt lost its index option")
		}
	}
}

func TestModelWithoutLifecycleTagsIsUnchanged(t *testing.T) {
	type Plain struct {
		ID        int `tango:"pk"`
		CreatedAt time.Time
	}
	registry := NewRegistry()
	if err := registry.Register(Plain{}); err != nil {
		t.Fatalf("Register error = %v", err)
	}
	meta, _ := registry.Get("Plain")
	for _, field := range meta.Fields {
		if field.Created || field.Updated || field.Deleted {
			t.Errorf("%s has lifecycle flags without a tag", field.Name)
		}
	}
}

func TestLifecycleTagsAreRefused(t *testing.T) {
	type WrongType struct {
		ID      int    `tango:"pk"`
		Created string `tango:"created"`
	}
	type PointerType struct {
		ID      int        `tango:"pk"`
		Created *time.Time `tango:"created"`
	}
	type TwoCreated struct {
		ID int       `tango:"pk"`
		A  time.Time `tango:"created"`
		B  time.Time `tango:"created"`
	}
	type TwoUpdated struct {
		ID int       `tango:"pk"`
		A  time.Time `tango:"updated"`
		B  time.Time `tango:"updated"`
	}
	type TwoDeleted struct {
		ID int       `tango:"pk"`
		A  time.Time `tango:"deleted"`
		B  time.Time `tango:"deleted"`
	}
	type CreatedAndUpdated struct {
		ID int       `tango:"pk"`
		A  time.Time `tango:"created,updated"`
	}
	type CreatedAndDeleted struct {
		ID int       `tango:"pk"`
		A  time.Time `tango:"deleted,created"`
	}
	type DeletedNotNull struct {
		ID int       `tango:"pk"`
		A  time.Time `tango:"deleted,notnull"`
	}
	type DeletedWithDefault struct {
		ID int       `tango:"pk"`
		A  time.Time `tango:"deleted,default=x"`
	}
	type PrimaryKeyCreated struct {
		ID time.Time `tango:"pk,created"`
	}
	type WithValue struct {
		ID int       `tango:"pk"`
		A  time.Time `tango:"created=now"`
	}

	cases := []struct {
		name    string
		value   any
		wantErr string
	}{
		{"string field", WrongType{}, "WrongType.Created"},
		{"pointer field", PointerType{}, "Created"},
		{"two created", TwoCreated{}, "TwoCreated"},
		{"two updated", TwoUpdated{}, "TwoUpdated"},
		{"two deleted", TwoDeleted{}, "TwoDeleted"},
		{"created and updated on one field", CreatedAndUpdated{}, "CreatedAndUpdated.A"},
		{"created and deleted on one field", CreatedAndDeleted{}, "CreatedAndDeleted.A"},
		{"deleted notnull", DeletedNotNull{}, "DeletedNotNull.A"},
		{"deleted with a default", DeletedWithDefault{}, "DeletedWithDefault.A"},
		{"primary key", PrimaryKeyCreated{}, "PrimaryKeyCreated.ID"},
		{"tag with a value", WithValue{}, "WithValue.A"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry := NewRegistry()
			err := registry.Register(tc.value)
			if err == nil {
				t.Fatal("Register error = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not name %q", err, tc.wantErr)
			}
			if tc.name != "string field" && tc.name != "pointer field" && !errors.Is(err, ErrInvalidFieldTag) {
				t.Errorf("error %v does not match ErrInvalidFieldTag", err)
			}
		})
	}
}

func TestCreatedAndUpdatedCarryTheNowDefault(t *testing.T) {
	type Event struct {
		ID        int       `tango:"pk"`
		CreatedAt time.Time `tango:"created"`
		UpdatedAt time.Time `tango:"updated,naive"`
		DeletedAt time.Time `tango:"deleted"`
		Seen      time.Time
	}
	registry := NewRegistry()
	if err := registry.Register(Event{}); err != nil {
		t.Fatalf("Register error = %v", err)
	}
	meta, _ := registry.Get("Event")
	want := map[string]string{"CreatedAt": "now", "UpdatedAt": "now_naive", "DeletedAt": "", "Seen": "", "ID": ""}
	for _, field := range meta.Fields {
		if field.DefaultKind != want[field.Name] || field.DefaultValue != "" {
			t.Errorf("%s default = %q/%q, want kind %q", field.Name, field.DefaultKind, field.DefaultValue, want[field.Name])
		}
	}
}

func TestCreatedWithAnExplicitDefaultIsRefused(t *testing.T) {
	type Clash struct {
		ID int       `tango:"pk"`
		At time.Time `tango:"created,default=x"`
	}
	err := NewRegistry().Register(Clash{})
	if err == nil || !errors.Is(err, ErrInvalidFieldTag) || !strings.Contains(err.Error(), "Clash.At") {
		t.Fatalf("Register error = %v, want an ErrInvalidFieldTag naming Clash.At", err)
	}
}
