package cloud

import (
	"fmt"
	"time"
)

func SavedImageName(name string, m Machine, now time.Time) (string, error) {
	if name == "" {
		name = fmt.Sprintf("%s-%s", m.Name, now.Format("20060102-1504"))
		if len(name) > 63 {
			name = name[len(name)-63:]
		}
		return name, nil
	}
	if !namePattern.MatchString(name) {
		return "", ValidationError{"name", "Use lowercase letters, digits and dashes, up to 63 characters."}
	}
	return name, nil
}

func RootDiskMB(m Machine) int {
	for _, d := range m.Disks {
		if d.Root {
			return d.SizeMB
		}
	}
	return m.DiskMB
}

func CanSaveImage(m Machine, q Quota) error {
	if err := NotBusy(m); err != nil {
		return err
	}
	if m.Status != StatusStopped {
		return StateError{"Stop the machine before you save it as an image, so its disk is copied in a consistent state."}
	}
	if size := RootDiskMB(m); size > 0 && !q.DiskMB.Allows(float64(size)) {
		return ValidationError{"name", fmt.Sprintf("The image would count %s toward your disk space, and %s is left.", gb(size), gb(int(q.DiskMB.Left())))}
	}
	return nil
}

func SavedImageFor(o Offer, id string) (Image, error) {
	for _, img := range o.Images {
		if img.ID == id {
			if !img.Deletable {
				return Image{}, StateError{"Lodger only deletes images it saved or imported for you."}
			}
			return img, nil
		}
	}
	return Image{}, ErrImageNotFound
}
