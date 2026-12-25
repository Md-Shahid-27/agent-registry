package cache

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

func TestModelCatalogExplicitUnrestrictedMode(t *testing.T) {
	c := NewModelCatalog(nil, true)
	if got := c.List(); len(got) != 0 {
		t.Fatalf("List() = %v, want empty", got)
	}
	if !c.Contains("any-model") {
		t.Fatal("empty catalog should permit any model")
	}

	var zero ModelCatalog
	if got := zero.List(); len(got) != 0 {
		t.Fatalf("zero.List() = %v, want empty", got)
	}
	if zero.Contains("any-model") {
		t.Fatal("zero catalog should deny any model")
	}
}

func TestModelCatalogNormalizesAndReturnsCopy(t *testing.T) {
	c := NewModelCatalog([]string{" gpt-4o ", "claude-3.7", "", "gpt-4o", "   ", "a-model"}, false)

	want := []string{"a-model", "claude-3.7", "gpt-4o"}
	got := c.List()
	if !slices.Equal(got, want) {
		t.Fatalf("List() = %v, want %v", got, want)
	}
	if !c.Contains("claude-3.7") || c.Contains("unknown") {
		t.Fatalf("Contains mismatch on populated catalog")
	}

	// Mutating returned slice must not affect internal snapshot.
	got[0] = "corrupted"
	if !slices.Equal(c.List(), want) {
		t.Fatalf("snapshot mutated via List() return slice: got %v, want %v", c.List(), want)
	}
}

func TestModelCatalogReloadAndReloadCSV(t *testing.T) {
	c := NewModelCatalog([]string{"m1"}, false)
	if !c.Contains("m1") || c.Contains("m2") {
		t.Fatal("initial state mismatch")
	}

	c.ReloadCSV(" m3 , m2 , m3 , ")
	if got := c.List(); !slices.Equal(got, []string{"m2", "m3"}) {
		t.Fatalf("after ReloadCSV: List() = %v, want [m2 m3]", got)
	}
	if c.Contains("m1") || !c.Contains("m2") || !c.Contains("m3") {
		t.Fatal("Contains mismatch after ReloadCSV")
	}

	c.ReloadCSV("  ,  ")
	if len(c.List()) != 0 || c.Contains("anything") {
		t.Fatal("ReloadCSV blank should deny all")
	}
}

func TestModelCatalogConcurrentReadsAndReloads(t *testing.T) {
	c := NewModelCatalog([]string{"m0", "m1"}, false)
	var wg sync.WaitGroup

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = c.List()
				_ = c.Contains("m1")
				_ = c.Contains("missing")
			}
		}()
	}

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				c.Reload([]string{fmt.Sprintf("m%d", id), "m1", "m2"})
				c.ReloadCSV("m1,m3")
			}
		}(i)
	}

	wg.Wait()
}
