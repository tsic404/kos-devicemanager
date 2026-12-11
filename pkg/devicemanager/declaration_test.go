package devicemanager

import (
	"testing"

	"github.com/tsic404/kosd/pkg/extension"
)

// TestDeclarationLoads checks that the kernel accepts the contribution and that
// the page states why it is read-only (KOSD-C-18, DEVICE-C-1).
func TestDeclarationLoads(t *testing.T) {
	loaded, err := Declaration().Load()
	if err != nil {
		t.Fatalf("load declaration: %v", err)
	}
	if len(loaded.Problems) != 0 {
		t.Fatalf("problems = %+v, want none", loaded.Problems)
	}
	if loaded.Identifier != Identifier || loaded.Version != Version {
		t.Fatalf("loaded %s@%s, want %s@%s", loaded.Identifier, loaded.Version, Identifier, Version)
	}
	if len(loaded.Contributions.Pages) != 1 || loaded.Contributions.Pages[0].ID != PageDevices {
		t.Fatalf("pages = %+v, want the device page", loaded.Contributions.Pages)
	}
	if !loaded.Contributions.Pages[0].ReadOnly || loaded.Contributions.Pages[0].ReadOnlyReason == "" {
		t.Fatal("the device page does not state why it is read-only")
	}
}

// TestDevicePage__DeclaresTheReadOnlyItemsAndTheirSources checks the page's
// public shape: four display items, each carrying the source type that judges
// it and the product item reference, with no action on a read-only page
// (DEVICE-AC-1, DEVICE-C-1, KOSD-C-53).
func TestDevicePage__DeclaresTheReadOnlyItemsAndTheirSources(t *testing.T) {
	page := DevicesPage()
	if !page.ReadOnly || page.ReadOnlyReason != ReadOnlyReason {
		t.Fatalf("page readOnly=%v reason=%q, want %q", page.ReadOnly, page.ReadOnlyReason, ReadOnlyReason)
	}
	want := []struct {
		id     string
		source string
	}{
		{ItemNodeSummary, extension.PageSourceObject},
		{ItemDeviceList, extension.PageSourceObject},
		{ItemLayerAlerts, extension.PageSourceComputed},
		{ItemFactStaleness, extension.PageSourceComputed},
	}
	if len(page.Items) != len(want) {
		t.Fatalf("page items = %+v, want the %d declared items", page.Items, len(want))
	}
	for index, item := range page.Items {
		if item.ID != want[index].id || item.Source != want[index].source {
			t.Fatalf("item %d = %+v, want %s from %s", index, item, want[index].id, want[index].source)
		}
		if item.Label == "" || item.Reference != Identifier+"/"+item.ID {
			t.Fatalf("item %+v carries no label or the product reference", item)
		}
		if item.Action != "" {
			t.Fatalf("a read-only item declares action %q", item.Action)
		}
	}
	if len(page.Actions) != 0 {
		t.Fatalf("a read-only page declares actions: %+v", page.Actions)
	}
}
