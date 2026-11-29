package cloud

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound             = errors.New("not found")
	ErrDiskNotFound         = errors.New("disk not found")
	ErrRestorePointNotFound = errors.New("restore point not found")
	ErrImageNotFound        = errors.New("image not found")
)

type EngineInfo struct {
	Name      string `json:"name"`
	ScopeKind string `json:"scopeKind"`
	Scope     string `json:"scope"`
	Owners    bool   `json:"owners"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
	Import    string `json:"import,omitempty"`
}

type Engine interface {
	Info(ctx context.Context) EngineInfo
	Offer(ctx context.Context) (Offer, error)
	Machines(ctx context.Context, group bool) ([]Machine, error)
	Machine(ctx context.Context, id string) (Machine, error)
	Create(ctx context.Context, spec Spec) (Machine, error)
	Delete(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Start(ctx context.Context, id string) error
	AddDisk(ctx context.Context, id string, sizeGB int) error
	RemoveDisk(ctx context.Context, id, diskID string) error
	SaveRestorePoint(ctx context.Context, id, name string) error
	Restore(ctx context.Context, id, restorePointID string) error
	DeleteRestorePoint(ctx context.Context, id, restorePointID string) error
	Resize(ctx context.Context, id string, cpu, memoryMB int) error
	SaveImage(ctx context.Context, id, name string) error
	DeleteImage(ctx context.Context, imageID string) error
	ImportImage(ctx context.Context, spec ImportSpec) error
}

type Offer struct {
	Images   []Image   `json:"images"`
	Sizes    []Size    `json:"sizes"`
	Networks []Network `json:"networks"`
	Keys     []SSHKey  `json:"keys"`
	Quota    Quota     `json:"quota"`
}

type Image struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	User         string `json:"user"`
	CPU          int    `json:"cpu"`
	MemoryMB     int    `json:"memoryMB"`
	Kind         Kind   `json:"kind"`
	Usable       bool   `json:"usable"`
	Problem      string `json:"problem,omitempty"`
	Limits       Limits `json:"limits"`
	SavedFrom    string `json:"savedFrom,omitempty"`
	ImportedFrom string `json:"importedFrom,omitempty"`
	SizeMB       int    `json:"sizeMB,omitempty"`
	Deletable    bool   `json:"deletable,omitempty"`
}

type Limits struct {
	MinCPU        int    `json:"minCPU"`
	MaxCPU        int    `json:"maxCPU"`
	MinMemoryMB   int    `json:"minMemoryMB"`
	MaxMemoryMB   int    `json:"maxMemoryMB"`
	MinDiskMB     int    `json:"minDiskMB"`
	DiskResizable bool   `json:"diskResizable"`
	DiskNote      string `json:"diskNote,omitempty"`
}

type Kind string

const (
	KindVM        Kind = "vm"
	KindContainer Kind = "container"
)

const UnknownFreeIPs = -1

type Size struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	CPU      int    `json:"cpu"`
	MemoryMB int    `json:"memoryMB"`
	DiskMB   int    `json:"diskMB,omitempty"`
	Fits     bool   `json:"fits"`
}

type Reach string

const (
	ReachPublic  Reach = "public"
	ReachPrivate Reach = "private"
	ReachNone    Reach = "none"
)

type Network struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Reach   Reach  `json:"reach"`
	FreeIPs int    `json:"freeIPs"`
	Usable  bool   `json:"usable"`
	Problem string `json:"problem,omitempty"`
}

type SSHKey struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Source string `json:"source"`
	Public string `json:"public"`
}

type Limit struct {
	Used      float64 `json:"used"`
	Max       float64 `json:"max"`
	Unlimited bool    `json:"unlimited"`
}

func (l Limit) Left() float64 {
	if l.Unlimited {
		return -1
	}
	return l.Max - l.Used
}

func (l Limit) Allows(extra float64) bool {
	return l.Unlimited || l.Used+extra <= l.Max
}

type Quota struct {
	CPU      Limit `json:"cpu"`
	MemoryMB Limit `json:"memoryMB"`
	VMs      Limit `json:"vms"`
	DiskMB   Limit `json:"diskMB"`
}

type Disk struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	SizeMB    int    `json:"sizeMB"`
	Root      bool   `json:"root"`
	Removable bool   `json:"removable"`
	Kept      bool   `json:"kept,omitempty"`
	Device    string `json:"device,omitempty"`
	Note      string `json:"note,omitempty"`
}

type Spec struct {
	Name      string `json:"name"`
	ImageID   string `json:"imageId"`
	SizeID    string `json:"sizeId"`
	NetworkID string `json:"networkId"`
	KeyID     string `json:"keyId"`
	CPU       int    `json:"cpu,omitempty"`
	MemoryMB  int    `json:"memoryMB,omitempty"`
	DiskGB    int    `json:"diskGB,omitempty"`
}

type Status string

const (
	StatusQueued   Status = "queued"
	StatusStarting Status = "starting"
	StatusRunning  Status = "running"
	StatusStopping Status = "stopping"
	StatusDeleting Status = "deleting"
	StatusStopped  Status = "stopped"
	StatusFailed   Status = "failed"
	StatusUnknown  Status = "unknown"
	StatusDeleted  Status = "deleted"
)

type Address struct {
	IP      string `json:"ip"`
	Version int    `json:"version"`
	Reach   Reach  `json:"reach"`
	Network string `json:"network"`
}

type Machine struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Status     Status    `json:"status"`
	EngineInfo string    `json:"engineInfo"`
	CPU        int       `json:"cpu"`
	MemoryMB   int       `json:"memoryMB"`
	DiskMB     int       `json:"diskMB,omitempty"`
	Disks      []Disk    `json:"disks"`
	Image      string    `json:"image"`
	ImageID    string    `json:"imageId,omitempty"`
	User       string    `json:"user"`
	Addresses  []Address `json:"addresses"`
	Created    time.Time `json:"created"`
	Owner      string    `json:"owner"`
	Mine       bool      `json:"mine"`
	Access     Access    `json:"access"`
	Progress   Progress  `json:"progress"`
	Problem    string    `json:"problem,omitempty"`
	Busy       string    `json:"busy,omitempty"`

	RestorePoints    []RestorePoint `json:"restorePoints"`
	RestorePointMB   int            `json:"restorePointMB,omitempty"`
	RestorePointsOff string         `json:"restorePointsOff,omitempty"`
	RestorePointsAll bool           `json:"restorePointsAllDisks,omitempty"`
}
