package clause_test

import (
	"testing"

	"github.com/ormy-go/ormy"
)

type batchArrayItem struct {
	Name string
	Seen bool
}

func (item *batchArrayItem) BeforeCreate(*ormy.DB) error {
	item.Seen = true
	return nil
}

func TestCreateInBatchesArray(t *testing.T) {
	items := [3]batchArrayItem{{Name: "first"}, {Name: "second"}, {Name: "last"}}
	query := db.Session(&ormy.Session{DryRun: true, SkipDefaultTransaction: true}).CreateInBatches(&items, 2)
	if query.Error != nil {
		t.Fatal(query.Error)
	}
	for _, item := range items {
		if !item.Seen {
			t.Errorf("create hook was not applied to %q", item.Name)
		}
	}
}
