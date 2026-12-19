// SPDX-License-Identifier: GPL-3.0-only

package optimize

import "testing"

func TestParsePlistXML(t *testing.T) {
	data := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>images</key>
  <array>
    <dict>
      <key>image-path</key><string>/tmp/test.dmg</string>
      <key>system-entities</key>
      <array>
        <dict><key>dev-entry</key><string>/dev/disk4</string><key>mount-point</key><string>/Volumes/Test</string></dict>
      </array>
    </dict>
  </array>
  <key>count</key><integer>1</integer>
</dict>
</plist>`
	v, err := parsePlistXML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	root, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("root = %T", v)
	}
	images, ok := root["images"].([]any)
	if !ok || len(images) != 1 {
		t.Fatalf("images = %#v", root["images"])
	}
	img := images[0].(map[string]any)
	if img["image-path"] != "/tmp/test.dmg" {
		t.Fatalf("image-path = %#v", img["image-path"])
	}
	ents := img["system-entities"].([]any)
	ent := ents[0].(map[string]any)
	if ent["mount-point"] != "/Volumes/Test" {
		t.Fatalf("mount-point = %#v", ent["mount-point"])
	}
	if root["count"] != "1" {
		t.Fatalf("count = %#v", root["count"])
	}
	empty, err := parsePlistXML([]byte(`<plist version="1.0"><dict><key>images</key><array/></dict></plist>`))
	if err != nil {
		t.Fatal(err)
	}
	if arr, ok := empty.(map[string]any)["images"].([]any); !ok || arr == nil || len(arr) != 0 {
		t.Fatalf("空数组 = %#v", empty)
	}
	if _, err := parsePlistXML([]byte("<plist><dict><key>a</key>")); err == nil {
		t.Fatal("坏 XML 应报错")
	}
}
