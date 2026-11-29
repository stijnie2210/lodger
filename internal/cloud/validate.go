package cloud

import (
	"fmt"
	"regexp"
)

var namePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type ValidationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e ValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

func Validate(spec Spec, offer Offer) error {
	if !namePattern.MatchString(spec.Name) {
		return ValidationError{"name", "Use lowercase letters, digits and dashes, up to 63 characters. It also becomes the hostname."}
	}
	img, ok := imageByID(offer, spec.ImageID)
	if !ok {
		return ValidationError{"imageId", "Pick an image you have access to."}
	}
	if !img.Usable {
		return ValidationError{"imageId", img.Problem}
	}
	size, err := ResolveSize(spec, img)
	if err != nil {
		return err
	}
	field := "sizeId"
	if size.ID == CustomSizeID {
		field = "cpu"
	}
	if !offer.Quota.CPU.Allows(float64(size.CPU)) {
		return ValidationError{field, "This doesn't fit in what's left of your CPU quota."}
	}
	if size.ID == CustomSizeID {
		field = "memory"
	}
	if !offer.Quota.MemoryMB.Allows(float64(size.MemoryMB)) {
		return ValidationError{field, "This doesn't fit in what's left of your memory quota."}
	}
	if !offer.Quota.VMs.Allows(1) {
		return ValidationError{"sizeId", "You've reached the maximum number of machines."}
	}
	net, ok := networkByID(offer, spec.NetworkID)
	if !ok {
		return ValidationError{"networkId", "Pick a network you have access to."}
	}
	if !net.Usable {
		return ValidationError{"networkId", net.Problem}
	}
	if !hasKey(offer, spec.KeyID) {
		return ValidationError{"keyId", "Pick an SSH key, otherwise you can't log in."}
	}
	return nil
}

func imageByID(o Offer, id string) (Image, bool) {
	for _, i := range o.Images {
		if i.ID == id {
			return i, true
		}
	}
	return Image{}, false
}

func networkByID(o Offer, id string) (Network, bool) {
	for _, n := range o.Networks {
		if n.ID == id {
			return n, true
		}
	}
	return Network{}, false
}

func hasKey(o Offer, id string) bool {
	_, ok := KeyByID(o, id)
	return ok
}

func KeyByID(o Offer, id string) (SSHKey, bool) {
	for _, k := range o.Keys {
		if k.ID == id {
			return k, true
		}
	}
	return SSHKey{}, false
}
