package cloud

import (
	"errors"
	"testing"
)

func TestValidateImport(t *testing.T) {
	o := Offer{Images: []Image{{Name: "taken"}}}
	field := func(err error) string {
		var verr ValidationError
		if errors.As(err, &verr) {
			return verr.Field
		}
		return ""
	}
	good := ImportSpec{Name: "noble", URL: "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img", User: "ubuntu"}
	if err := ValidateImport(good, ImportFromURL, o); err != nil {
		t.Errorf("good URL import: %v", err)
	}
	cases := []struct {
		spec  ImportSpec
		kind  string
		field string
	}{
		{ImportSpec{Name: "taken", URL: good.URL, User: "ubuntu"}, ImportFromURL, "name"},
		{ImportSpec{Name: "x", URL: "ftp://host/img", User: "ubuntu"}, ImportFromURL, "url"},
		{ImportSpec{Name: "x", URL: "file:///etc/passwd", User: "ubuntu"}, ImportFromURL, "url"},
		{ImportSpec{Name: "x", URL: good.URL, User: "Root User"}, ImportFromURL, "user"},
		{ImportSpec{Name: "x", Alias: "rockylinux/9/cloud"}, ImportFromImageServer, "kind"},
		{ImportSpec{Name: "x", Alias: "../etc", Kind: KindVM}, ImportFromImageServer, "alias"},
	}
	for _, c := range cases {
		if got := field(ValidateImport(c.spec, c.kind, o)); got != c.field {
			t.Errorf("%+v: field %q, want %q", c.spec, got, c.field)
		}
	}
	if err := ValidateImport(ImportSpec{Name: "rocky9", Alias: "rockylinux/9/cloud", Kind: KindContainer}, ImportFromImageServer, o); err != nil {
		t.Errorf("good image server import: %v", err)
	}
	var serr StateError
	if err := ValidateImport(good, "", o); !errors.As(err, &serr) {
		t.Errorf("an engine without import refuses: %v", err)
	}
	if GuessUser("https://cloud-images.ubuntu.com/noble/x.img") != "ubuntu" || GuessUser("debian-13-genericcloud-amd64.qcow2") != "debian" || GuessUser("mystery.img") != "" {
		t.Error("guessing the user from the source")
	}
}
