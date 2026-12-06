package model_test

import (
	"errors"
	"testing"

	"github.com/angvp/tango/model"
)

type priced struct {
	ID    int64         `tango:"pk"`
	Price model.Decimal `tango:"decimal=10:2,notnull,default=0"`
	Tax   model.Decimal `tango:"decimal=5:3,index"`
}

func TestDecimalTagFillsFieldMeta(t *testing.T) {
	r := model.NewRegistry()
	if err := r.Register(priced{}); err != nil {
		t.Fatal(err)
	}
	meta, _ := r.Get("priced")
	price, tax := meta.Fields[1], meta.Fields[2]
	if price.DecimalPrecision != 10 || price.DecimalScale != 2 || !price.NotNull || price.DefaultKind != "integer" || price.DefaultValue != "0" {
		t.Errorf("price = %+v", price)
	}
	if tax.DecimalPrecision != 5 || tax.DecimalScale != 3 || !tax.Indexed {
		t.Errorf("tax = %+v", tax)
	}
}

func TestDecimalTagIsRequiredAndChecked(t *testing.T) {
	type noTag struct {
		ID int64         `tango:"pk"`
		P  model.Decimal ``
	}
	type bare struct {
		ID int64         `tango:"pk"`
		P  model.Decimal `tango:"decimal"`
	}
	type comma struct {
		ID int64         `tango:"pk"`
		P  model.Decimal `tango:"decimal=10,2"`
	}
	type tooBig struct {
		ID int64         `tango:"pk"`
		P  model.Decimal `tango:"decimal=19:2"`
	}
	type scaleOver struct {
		ID int64         `tango:"pk"`
		P  model.Decimal `tango:"decimal=4:5"`
	}
	type zero struct {
		ID int64         `tango:"pk"`
		P  model.Decimal `tango:"decimal=0:0"`
	}
	type fractionalDefault struct {
		ID int64         `tango:"pk"`
		P  model.Decimal `tango:"decimal=10:2,default=1.50"`
	}
	type onInt struct {
		ID int64 `tango:"pk"`
		N  int64 `tango:"decimal=10:2"`
	}
	type asKey struct {
		P model.Decimal `tango:"pk,decimal=10:2"`
	}
	for name, m := range map[string]any{"no tag": noTag{}, "bare": bare{}, "comma": comma{}, "too big": tooBig{}, "scale over precision": scaleOver{}, "zero precision": zero{}, "fractional default": fractionalDefault{}, "on an int": onInt{}, "as the key": asKey{}} {
		if err := model.NewRegistry().Register(m); !errors.Is(err, model.ErrInvalidFieldTag) {
			t.Errorf("%s: err = %v, want ErrInvalidFieldTag", name, err)
		}
	}
}
