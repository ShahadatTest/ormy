package clause_test

import (
	"testing"

	"github.com/ormy-go/ormy"
)

func TestInstanceSettingsBelongToOneStatement(t *testing.T) {
	parent := db.Session(&ormy.Session{Initialized: true})
	parent.Set("shared", "session")
	parent.InstanceSet("shared", "parent")
	child := parent.Session(&ormy.Session{Initialized: true})
	if value, ok := child.Get("shared"); !ok || value != "session" {
		t.Fatalf("cloned session setting = %v, %v", value, ok)
	}
	if value, ok := child.InstanceGet("shared"); ok {
		t.Fatalf("child inherited instance setting %v", value)
	}
	child.InstanceSet("shared", "child")
	if value, ok := child.InstanceGet("shared"); !ok || value != "child" {
		t.Fatalf("child instance setting = %v, %v", value, ok)
	}
	if value, ok := parent.InstanceGet("shared"); !ok || value != "parent" {
		t.Fatalf("parent instance setting = %v, %v", value, ok)
	}
}

func BenchmarkInstanceSettings(b *testing.B) {
	const key = "started_transaction"
	b.Run("Set", func(b *testing.B) {
		tx := db.Session(&ormy.Session{Initialized: true})
		b.ReportAllocs()
		for b.Loop() {
			tx.InstanceSet(key, true)
		}
	})
	b.Run("Get", func(b *testing.B) {
		tx := db.Session(&ormy.Session{Initialized: true}).InstanceSet(key, true)
		b.ReportAllocs()
		for b.Loop() {
			tx.InstanceGet(key)
		}
	})
}
