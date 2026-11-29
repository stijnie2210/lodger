package cloud

import (
	"net/url"
	"regexp"
	"strings"
)

const (
	ImportFromURL         = "url"
	ImportFromImageServer = "image-server"
	DefaultImageServer    = "https://images.linuxcontainers.org"
)

type ImportSpec struct {
	Name   string `json:"name"`
	URL    string `json:"url,omitempty"`
	User   string `json:"user,omitempty"`
	Alias  string `json:"alias,omitempty"`
	Server string `json:"server,omitempty"`
	Kind   Kind   `json:"kind,omitempty"`
}

var (
	userPattern  = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	aliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)
)

var knownUsers = []struct{ hint, user string }{
	{"ubuntu", "ubuntu"},
	{"debian", "debian"},
	{"rocky", "rocky"},
	{"alma", "almalinux"},
	{"fedora", "fedora"},
	{"centos", "cloud-user"},
	{"opensuse", "opensuse"},
	{"arch", "arch"},
}

func ImageServer(spec ImportSpec) string {
	if spec.Server == "" {
		return DefaultImageServer
	}
	return strings.TrimRight(spec.Server, "/")
}

func GuessUser(source string) string {
	s := strings.ToLower(source)
	for _, k := range knownUsers {
		if strings.Contains(s, k.hint) {
			return k.user
		}
	}
	return ""
}

func ValidateImport(spec ImportSpec, kind string, o Offer) error {
	if !namePattern.MatchString(spec.Name) {
		return ValidationError{"name", "Use lowercase letters, digits and dashes, up to 63 characters."}
	}
	for _, img := range o.Images {
		if img.Name == spec.Name {
			return ValidationError{"name", "There's already an image with that name."}
		}
	}
	switch kind {
	case ImportFromURL:
		u, err := url.Parse(spec.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return ValidationError{"url", "Give the full address of the image file, starting with https://."}
		}
		if !userPattern.MatchString(spec.User) {
			return ValidationError{"user", "Give the user the image's cloud-init creates, such as ubuntu or debian."}
		}
	case ImportFromImageServer:
		if spec.Server != "" {
			u, err := url.Parse(spec.Server)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
				return ValidationError{"server", "Give the image server's address, starting with https://."}
			}
		}
		if !aliasPattern.MatchString(spec.Alias) {
			return ValidationError{"alias", "Give the image's name on the server, such as debian/13/cloud."}
		}
		if spec.Kind != KindVM && spec.Kind != KindContainer {
			return ValidationError{"kind", "Choose a container or a virtual machine."}
		}
	default:
		return StateError{"This cloud doesn't let Lodger import images."}
	}
	return nil
}
