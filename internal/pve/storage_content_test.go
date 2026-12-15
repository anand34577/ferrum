package pve

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStorageContentItemNumericFields(t *testing.T) {
	body := []byte(`{"data":[
		{"volid":"local:iso/a.iso","content":"iso","size":42,"ctime":1781588858},
		{"volid":"local-lvm:base-8109-disk-0","content":"images","format":"raw","size":"4294967296","vmid":"8109","ctime":"1794483574"},
		{"volid":"local:iso/missing.iso","content":"iso"},
		{"volid":"local:backup/vzdump-qemu-100.vma.zst","content":"backup","vmid":100,"ctime":null,"protected":"1"},
		{"volid":"local:backup/vzdump-lxc-101.tar.zst","content":"backup","vmid":101,"ctime":"","protected":true}
	]}`)
	var out struct {
		Data []StorageContentItem `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	want := []StorageContentItem{
		{VolID: "local:iso/a.iso", Content: "iso", Size: 42, CTime: 1781588858},
		{VolID: "local-lvm:base-8109-disk-0", Content: "images", Format: "raw", Size: 4294967296, VMID: 8109, CTime: 1794483574},
		{VolID: "local:iso/missing.iso", Content: "iso"},
		{VolID: "local:backup/vzdump-qemu-100.vma.zst", Content: "backup", VMID: 100, Protected: 1},
		{VolID: "local:backup/vzdump-lxc-101.tar.zst", Content: "backup", VMID: 101, Protected: 1},
	}
	if len(out.Data) != len(want) {
		t.Fatalf("items: got %d, want %d", len(out.Data), len(want))
	}
	for i := range want {
		if out.Data[i] != want[i] {
			t.Errorf("item %d:\n got  %+v\n want %+v", i, out.Data[i], want[i])
		}
	}

	// The API re-encodes these for the frontend, which expects numbers.
	encoded, err := json.Marshal(out.Data[1])
	if err != nil {
		t.Fatal(err)
	}
	for _, frag := range []string{`"size":4294967296`, `"vmid":8109`, `"ctime":1794483574`} {
		if !strings.Contains(string(encoded), frag) {
			t.Errorf("marshal: %s missing %s", encoded, frag)
		}
	}
}

func TestStorageContentItemRejectsNonNumeric(t *testing.T) {
	for _, field := range []string{"size", "vmid", "ctime", "protected"} {
		var item StorageContentItem
		err := json.Unmarshal([]byte(`{"volid":"local-lvm:x","content":"images","`+field+`":"not-a-number"}`), &item)
		if err == nil {
			t.Errorf("%s: expected a non-numeric string to fail", field)
		}
	}
}
