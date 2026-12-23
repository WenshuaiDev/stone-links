package material

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	in "stone-links/server/internal/modules/identity/port/inbound"
)

func TestMaterialURL(t *testing.T) {
	for _, bad := range []string{"https://localhost/read", "https://192.168.0.1/doc", "https://[::1]", "https://localhost.test/site", "https://1234", "https://device.internal/", "https://10.0.0.1.nip.io/site",
		"https://user:password@example.org", "javascript:print()", "file:///etc", "http://example.org",
		"https://example.org/tool?access_token=test", "https://example.org/file?X-Amz-Signature=some", "https://example.org/%0a",
		"https://host.local/a", "https://example.org/" + strings.Repeat("a", 2048)} {
		if externalURL(bad) {
			t.Fatal("invalid external URL accepted")
		}
	}
	if !externalURL("https://manuals.example.org/support?id=23&lang=zh") {
		t.Fatal("public external URL rejected")
	}
}

func TestMaterialDeclaration(t *testing.T) {
	hash := digest([]byte("content"))
	for ext, mime := range formats {
		max := int64(20 << 20)
		if strings.HasPrefix(mime, "image/") {
			max = 8 << 20
		}
		if checkFile("现场"+ext, mime, max, hash) != nil || checkFile("现场"+ext, mime, max+1, hash) == nil || checkFile("invalid.exe", mime, max, hash) == nil ||
			checkFile("现场"+ext, mime, 0, hash) == nil || checkFile("../现场"+ext, mime, 1, hash) == nil || checkFile("现场"+ext, mime, 1, "sha256") == nil {
			t.Fatal("invalid file declaration", ext)
		}
	}
}

func TestMaterialPreviewFrames(t *testing.T) {
	var img bytes.Buffer
	if err := jpeg.Encode(&img, image.NewRGBA(image.Rect(0, 0, 13, 8)), nil); err != nil {
		t.Fatal(err)
	}
	data := func(w, h, n uint32, finish bool) *bytes.Buffer {
		var b bytes.Buffer
		if err := binary.Write(&b, binary.BigEndian, [3]uint32{w, h, n}); err != nil {
			t.Fatal(err)
		}
		b.Write(img.Bytes())
		if finish {
			b.Write(make([]byte, 12))
		}
		return &b
	}
	size := uint32(img.Len())
	if pages, err := decodeFrames(data(13, 8, size, true)); err != nil || len(pages) != 1 || !bytes.Equal(pages[0].data, img.Bytes()) {
		t.Fatal("valid frame rejected")
	}
	for _, bad := range []*bytes.Buffer{data(13, 8, size, false), data(15, 8, size, true), data(2049, 8, size, true), data(13, 8, 1<<30, true)} {
		if _, err := decodeFrames(bad); err == nil {
			t.Fatal("invalid preview accepted")
		}
	}
}

func TestMaterialBoundSources(t *testing.T) {
	p := in.Plan{PermissionCode: "device.material.preview", Branches: []in.Branch{{GrantID: "one", GrantVersion: 1, RoleVersion: 2, Required: []in.Binding{{PermissionCode: "device.item.read", Generation: "two", Groups: []in.Group{{ID: "one"}}}}}}}
	before := credentials(p, "link-1")[0]
	if before == credentials(p, "link-2")[0] {
		t.Fatal("old association was transferable")
	}
	p.Branches[0].RoleVersion++
	if before == credentials(p, "link-1")[0] {
		t.Fatal("role change was not bound")
	}
	p.Branches[0].RoleVersion--
	p.Branches[0].GrantVersion++
	if before == credentials(p, "link-1")[0] {
		t.Fatal("grant change was not bound")
	}
	p.Branches[0].GrantVersion--
	p.Branches[0].Required[0].Groups[0].ID = "replacement"
	if before == credentials(p, "link-1")[0] {
		t.Fatal("condition change was not bound")
	}
}
