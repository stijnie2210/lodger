package opennebula

import (
	"encoding/xml"
	"os"
	"strings"
	"testing"
	"time"

	dyn "github.com/OpenNebula/one/src/oca/go/src/goca/dynamic"
	"github.com/OpenNebula/one/src/oca/go/src/goca/schemas/group"
	"github.com/OpenNebula/one/src/oca/go/src/goca/schemas/shared"
	tmpl "github.com/OpenNebula/one/src/oca/go/src/goca/schemas/template"
	"github.com/OpenNebula/one/src/oca/go/src/goca/schemas/user"
	vn "github.com/OpenNebula/one/src/oca/go/src/goca/schemas/virtualnetwork"
	"github.com/OpenNebula/one/src/oca/go/src/goca/schemas/vm"

	"github.com/stijnie2210/lodger/internal/cloud"
)

func load(t *testing.T, name string, v any) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal(data, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestPlanNetworks(t *testing.T) {
	var pool vn.Pool
	load(t, "vnet_pool.xml", &pool)

	got := map[string]netPlan{}
	for _, v := range pool.VirtualNetworks {
		p := plan(v)
		got[p.network.Name] = p
	}

	internal := got["internal"]
	if !internal.network.Usable || internal.network.Reach != cloud.ReachPrivate || internal.network.FreeIPs != 47 {
		t.Errorf("internal: %+v", internal.network)
	}
	if internal.arID != "1" {
		t.Errorf("internal should pin the IP range behind the free MAC-only range, got AR %q", internal.arID)
	}

	public := got["public"]
	if !public.network.Usable || public.network.Reach != cloud.ReachPublic || public.network.FreeIPs != 8 || public.arID != "" {
		t.Errorf("public: %+v ar=%q", public.network, public.arID)
	}

	l2 := got["storage-l2"]
	if l2.network.Usable || !strings.Contains(l2.network.Problem, "MAC") {
		t.Errorf("storage-l2 should be unusable with a MAC explanation: %+v", l2.network)
	}

	full := got["full"]
	if full.network.Usable || !strings.Contains(full.network.Problem, "No free") {
		t.Errorf("full: %+v", full.network)
	}
}

func TestMachine(t *testing.T) {
	var v vm.VM
	load(t, "vm.xml", &v)

	m := machine(&v, map[string]string{"210": "Ubuntu 26.04"}, "tenant", time.Now(), time.Time{})
	if m.ImageID != "210" {
		t.Errorf("ImageID = %q, want the template id", m.ImageID)
	}
	if m.Status != cloud.StatusRunning || m.CPU != 2 || m.MemoryMB != 4096 || m.User != "ubuntu" || m.Image != "Ubuntu 26.04" {
		t.Errorf("machine: %+v", m)
	}
	if m.Owner != "tenant" || !m.Mine {
		t.Errorf("owner: %q mine=%v", m.Owner, m.Mine)
	}
	if other := machine(&v, nil, "someone-else", time.Now(), time.Time{}); other.Mine {
		t.Error("a machine owned by tenant is not mine for someone-else")
	}
	if len(m.Addresses) != 3 {
		t.Fatalf("addresses: %+v", m.Addresses)
	}
	if m.Access.Command != "ssh ubuntu@203.0.113.7" || !m.Access.Ready || m.Access.Reach != cloud.ReachPublic {
		t.Errorf("access: %+v", m.Access)
	}
}

func TestStatus(t *testing.T) {
	cases := map[[2]string]cloud.Status{
		{"PENDING", ""}:                 cloud.StatusQueued,
		{"ACTIVE", "PROLOG"}:            cloud.StatusStarting,
		{"ACTIVE", "BOOT"}:              cloud.StatusStarting,
		{"ACTIVE", "RUNNING"}:           cloud.StatusRunning,
		{"ACTIVE", "BOOT_FAILURE"}:      cloud.StatusFailed,
		{"ACTIVE", "SHUTDOWN"}:          cloud.StatusDeleting,
		{"ACTIVE", "EPILOG"}:            cloud.StatusDeleting,
		{"ACTIVE", "CLEANUP_DELETE"}:    cloud.StatusDeleting,
		{"ACTIVE", "SHUTDOWN_POWEROFF"}: cloud.StatusStopping,
		{"ACTIVE", "EPILOG_STOP"}:       cloud.StatusStopping,
		{"ACTIVE", "BOOT_POWEROFF"}:     cloud.StatusStarting,
		{"ACTIVE", "UNKNOWN"}:           cloud.StatusUnknown,
		{"POWEROFF", ""}:                cloud.StatusStopped,
		{"CLONING_FAILURE", ""}:         cloud.StatusFailed,
		{"DONE", ""}:                    cloud.StatusDeleted,
	}
	for in, want := range cases {
		if got := status(in[0], in[1]); got != want {
			t.Errorf("status(%s, %s) = %s, want %s", in[0], in[1], got, want)
		}
	}
}

func TestQuotaTakesTightestOfUserAndGroup(t *testing.T) {
	var u user.User
	var g group.Group
	load(t, "user.xml", &u)
	load(t, "group.xml", &g)

	q := combineQuota(u.QuotasList, u.DefaultUserQuotas, g.QuotasList, g.DefaultGroupQuotas)
	if q.CPU.Unlimited || q.CPU.Max != 16 || q.CPU.Used != 9 {
		t.Errorf("cpu should come from the group: %+v", q.CPU)
	}
	if q.MemoryMB.Unlimited || q.MemoryMB.Max != 32768 {
		t.Errorf("memory: %+v", q.MemoryMB)
	}
	if q.VMs.Unlimited || q.VMs.Max != 10 || q.VMs.Used != 6 {
		t.Errorf("vms should come from the user default: %+v", q.VMs)
	}

	sizes := cloud.Sizes(q)
	fits := map[string]bool{}
	for _, s := range sizes {
		fits[s.ID] = s.Fits
	}
	if !fits["l"] || fits["xl"] {
		t.Errorf("with 7 CPU and 16 GB left, large fits and extra large doesn't: %+v", fits)
	}
}

func TestNoQuotaMeansUnlimited(t *testing.T) {
	var empty user.User
	q := combineQuota(empty.QuotasList, empty.DefaultUserQuotas, empty.QuotasList, empty.DefaultUserQuotas)
	if !q.CPU.Unlimited || !q.MemoryMB.Unlimited || !q.VMs.Unlimited {
		t.Errorf("%+v", q)
	}
}

func TestExtraTemplate(t *testing.T) {
	var base tmpl.Template
	load(t, "template.xml", &base)

	size, _ := cloud.SizeByID("m")
	key := `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIChosen me "quoted" <laptop>`
	out := extraTemplate(&base.Template, size, "12", "10.42.7.5", key)

	var parsed dyn.Template
	if err := xml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("extra template is not valid XML: %v\n%s", err, out)
	}
	for k, want := range map[string]string{"CPU": "2", "VCPU": "2", "MEMORY": "4096"} {
		if got, _ := parsed.GetStr(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if nics := parsed.GetVectors("NIC"); len(nics) != 1 {
		t.Fatalf("want exactly one NIC, got %d", len(nics))
	}
	if got, _ := parsed.GetStrFromVec("NIC", "IP"); got != "10.42.7.5" {
		t.Errorf("IP = %q", got)
	}

	ctx, err := parsed.GetVector("CONTEXT")
	if err != nil {
		t.Fatal(err)
	}
	get := func(k string) string { v, _ := ctx.GetStr(k); return v }
	if get("SSH_PUBLIC_KEY") != key {
		t.Errorf("SSH_PUBLIC_KEY = %q", get("SSH_PUBLIC_KEY"))
	}
	if get("NETWORK") != "YES" {
		t.Errorf("NETWORK = %q", get("NETWORK"))
	}
	if get("ETH0_IP") != "" {
		t.Error("ETH0_* from the template must not survive, the NIC is replaced")
	}
	if get("USERNAME") != "ubuntu" || get("VM_NAME") != "$NAME" || get("SET_HOSTNAME") != "$NAME" {
		t.Errorf("context from the template must be kept: %s", out)
	}
	wantScript := "echo \"hello\" > /tmp/x\nufw allow from 10.0.0.0/8 & echo <done>"
	if get("START_SCRIPT") != wantScript {
		t.Errorf("START_SCRIPT = %q", get("START_SCRIPT"))
	}
	if len(ctx.GetPairs("SSH_PUBLIC_KEY")) != 1 || len(ctx.GetPairs("NETWORK")) != 1 {
		t.Errorf("replaced keys must appear once: %s", out)
	}
}

func TestImages(t *testing.T) {
	var base tmpl.Template
	load(t, "template.xml", &base)
	imgs := images(&tmpl.Pool{Templates: []tmpl.Template{base}}, map[int]diskImage{77: {sizeMB: 2252}}, "tenant")
	if len(imgs) != 1 || imgs[0].ID != "210" || imgs[0].User != "ubuntu" || imgs[0].CPU != 1 || imgs[0].MemoryMB != 2048 {
		t.Errorf("%+v", imgs)
	}
}

func TestProfileKeys(t *testing.T) {
	var u user.User
	load(t, "user.xml", &u)
	raw, _ := u.Template.GetStr("SSH_PUBLIC_KEY")
	keys := cloud.ParseAuthorizedKeys(raw, "OpenNebula profile")
	if len(keys) != 1 || keys[0].Label != "tenant@laptop" {
		t.Errorf("%+v", keys)
	}
}

func TestProgress(t *testing.T) {
	var v vm.VM
	load(t, "vm.xml", &v)
	m := machine(&v, nil, "tenant", time.Now(), time.Time{})
	p := m.Progress
	if p.Current != cloud.StageRunning || p.Failed || len(p.Stages) != 4 {
		t.Fatalf("%+v", p)
	}
	if p.Stages[0].At == nil || p.Stages[0].At.Unix() != 1764000000 || p.Stages[1].At.Unix() != 1764000006 || p.Stages[2].At.Unix() != 1764000020 {
		t.Errorf("stamps: %+v", p.Stages)
	}
	if p.Stages[3].At != nil {
		t.Errorf("OpenNebula has no running timestamp, got %v", p.Stages[3].At)
	}

	cases := map[[2]string]int{
		{"PENDING", ""}:              cloud.StageQueued,
		{"ACTIVE", "PROLOG"}:         cloud.StagePreparing,
		{"ACTIVE", "PROLOG_FAILURE"}: cloud.StagePreparing,
		{"ACTIVE", "BOOT"}:           cloud.StageBooting,
		{"ACTIVE", "BOOT_FAILURE"}:   cloud.StageBooting,
		{"ACTIVE", "RUNNING"}:        cloud.StageRunning,
		{"POWEROFF", ""}:             cloud.StageRunning,
	}
	for in, want := range cases {
		if got := stage(in[0], in[1]); got != want {
			t.Errorf("stage(%s, %s) = %d, want %d", in[0], in[1], got, want)
		}
	}
}

func TestWaitsForReportReady(t *testing.T) {
	raw, err := os.ReadFile("testdata/vm.xml")
	if err != nil {
		t.Fatal(err)
	}
	withReport := strings.Replace(string(raw), "<USERNAME><![CDATA[ubuntu]]></USERNAME></CONTEXT>", "<USERNAME><![CDATA[ubuntu]]></USERNAME><REPORT_READY><![CDATA[YES]]></REPORT_READY><ONEGATE_ENDPOINT><![CDATA[http://10.42.7.1:5030]]></ONEGATE_ENDPOINT></CONTEXT>", 1)
	if withReport == string(raw) {
		t.Fatal("fixture changed: no CONTEXT to extend")
	}
	booted := time.Unix(1764000020, 0)

	var v vm.VM
	if err := xml.Unmarshal([]byte(withReport), &v); err != nil {
		t.Fatal(err)
	}
	m := machine(&v, nil, "tenant", booted.Add(20*time.Second), time.Time{})
	if m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StageBooting || m.Access.Ready {
		t.Errorf("not ready yet: %s %d ready=%v", m.Status, m.Progress.Current, m.Access.Ready)
	}
	if late := machine(&v, nil, "tenant", booted.Add(6*time.Minute), time.Time{}); late.Status != cloud.StatusRunning || !strings.Contains(late.Problem, "didn't report") {
		t.Errorf("gave up waiting: %s %q", late.Status, late.Problem)
	}

	ready := strings.Replace(withReport, "<USER_TEMPLATE></USER_TEMPLATE>", "<USER_TEMPLATE><READY><![CDATA[YES]]></READY></USER_TEMPLATE>", 1)
	var r vm.VM
	if err := xml.Unmarshal([]byte(ready), &r); err != nil {
		t.Fatal(err)
	}
	if m := machine(&r, nil, "tenant", booted.Add(20*time.Second), time.Time{}); m.Status != cloud.StatusRunning || m.Problem != "" {
		t.Errorf("ready: %s %q", m.Status, m.Problem)
	}

	resumed := booted.Add(time.Hour)
	if m := machine(&v, nil, "tenant", resumed.Add(30*time.Second), resumed); m.Status != cloud.StatusStarting {
		t.Errorf("the grace period counts from a resume: %s", m.Status)
	}

	var plain vm.VM
	xml.Unmarshal(raw, &plain)
	m = machine(&plain, nil, "tenant", booted.Add(time.Second), time.Time{})
	if m.Status != cloud.StatusRunning || !m.Access.Ready {
		t.Errorf("templates without REPORT_READY stay as they were: %s", m.Status)
	}
	if !strings.Contains(m.Access.Hint, "first boot") {
		t.Errorf("without a ready signal the hint says the first boot may still run: %q", m.Access.Hint)
	}
	if m := machine(&plain, nil, "tenant", booted.Add(11*time.Minute), time.Time{}); strings.Contains(m.Access.Hint, "first boot") {
		t.Errorf("after ten minutes the first-boot note goes: %q", m.Access.Hint)
	}

	noGate := strings.Replace(withReport, "<ONEGATE_ENDPOINT><![CDATA[http://10.42.7.1:5030]]></ONEGATE_ENDPOINT>", "", 1)
	var ng vm.VM
	if err := xml.Unmarshal([]byte(noGate), &ng); err != nil {
		t.Fatal(err)
	}
	if m := machine(&ng, nil, "tenant", booted.Add(20*time.Second), time.Time{}); m.Status != cloud.StatusRunning || !strings.Contains(m.Access.Hint, "first boot") {
		t.Errorf("REPORT_READY without a OneGate endpoint can't report, so Lodger doesn't wait for it: %s %q", m.Status, m.Access.Hint)
	}
}

func TestDoesntWaitWhenOneGateIsDown(t *testing.T) {
	raw, _ := os.ReadFile("testdata/vm.xml")
	withReport := strings.Replace(string(raw), "<USERNAME><![CDATA[ubuntu]]></USERNAME></CONTEXT>", "<USERNAME><![CDATA[ubuntu]]></USERNAME><REPORT_READY><![CDATA[YES]]></REPORT_READY><ONEGATE_ENDPOINT><![CDATA[https://gate.example.net]]></ONEGATE_ENDPOINT></CONTEXT>", 1)
	var v vm.VM
	if err := xml.Unmarshal([]byte(withReport), &v); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1764000020, 0).Add(20 * time.Second)
	var asked string
	down := func(endpoint string) bool { asked = endpoint; return true }
	if machineWith(&v, nil, "someone-else", at, time.Time{}, down); asked != "" {
		t.Errorf("Lodger only asks the OneGate of your own machines, not one a group member's machine names: asked %q", asked)
	}
	m := machineWith(&v, nil, "tenant", at, time.Time{}, down)
	if asked != "https://gate.example.net" {
		t.Errorf("asked about %q", asked)
	}
	if m.Status != cloud.StatusRunning || !strings.Contains(m.Access.Hint, "first boot") {
		t.Errorf("with OneGate down nothing can report READY: %s %q", m.Status, m.Access.Hint)
	}
	up := func(string) bool { return false }
	if m := machineWith(&v, nil, "tenant", at, time.Time{}, up); m.Status != cloud.StatusStarting {
		t.Errorf("with OneGate up Lodger waits: %s", m.Status)
	}
}

func TestExtraTemplateAsksForReady(t *testing.T) {
	var base tmpl.Template
	load(t, "template.xml", &base)
	out := extraTemplate(&base.Template, cloud.Size{CPU: 1, MemoryMB: 1024}, "12", "", "k")
	var parsed dyn.Template
	if err := xml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatal(err)
	}
	ctx, _ := parsed.GetVector("CONTEXT")
	for k, want := range map[string]string{"REPORT_READY": "YES", "TOKEN": "YES"} {
		if got, _ := ctx.GetStr(k); got != want {
			t.Errorf("%s = %q, want %q: %s", k, got, want, out)
		}
	}

	var decided tmpl.Template
	raw, _ := os.ReadFile("testdata/template.xml")
	withNo := strings.Replace(string(raw), "<CONTEXT>", "<CONTEXT><REPORT_READY><![CDATA[NO]]></REPORT_READY>", 1)
	if withNo == string(raw) {
		t.Fatal("fixture changed: no CONTEXT")
	}
	if err := xml.Unmarshal([]byte(withNo), &decided); err != nil {
		t.Fatal(err)
	}
	out = extraTemplate(&decided.Template, cloud.Size{CPU: 1, MemoryMB: 1024}, "12", "", "k")
	if strings.Count(out, "<REPORT_READY>") != 1 || !strings.Contains(out, "<REPORT_READY>NO</REPORT_READY>") || strings.Contains(out, "<TOKEN>") {
		t.Errorf("a template that sets REPORT_READY decides: %s", out)
	}
}

func TestLimitsFromTemplate(t *testing.T) {
	var base tmpl.Template
	load(t, "template.xml", &base)
	l := limits(&base.Template, map[int]diskImage{77: {sizeMB: 2252}})
	if l.MinCPU != 1 || l.MaxCPU != 4 || l.MinMemoryMB != 512 || l.MaxMemoryMB != 8192 {
		t.Errorf("ranges from USER_INPUTS: %+v", l)
	}
	if !l.DiskResizable || l.MinDiskMB != 2252 {
		t.Errorf("disk: %+v", l)
	}
	if p := limits(&base.Template, map[int]diskImage{77: {sizeMB: 2252, persistent: true}}); p.DiskResizable || p.DiskNote == "" {
		t.Errorf("persistent image: %+v", p)
	}
	if u := limits(&base.Template, nil); u.DiskResizable || u.DiskNote == "" {
		t.Errorf("unreadable image: %+v", u)
	}
}

func TestUserInputList(t *testing.T) {
	var tpl vm.Template
	inputs := tpl.AddVector("USER_INPUTS")
	inputs.AddPair("VCPU", "O|list|Cores|2,4,8|2")
	inputs.AddPair("MEMORY", "M|fixed|| |1024")
	if lo, hi, ok := userInputRange(&tpl, "VCPU"); !ok || lo != 2 || hi != 8 {
		t.Errorf("list: %v %v %v", lo, hi, ok)
	}
	if _, _, ok := userInputRange(&tpl, "MEMORY"); ok {
		t.Error("a fixed input is not a range")
	}
}

func TestExtraTemplateWithDisk(t *testing.T) {
	var base tmpl.Template
	load(t, "template.xml", &base)
	size := cloud.Size{ID: cloud.CustomSizeID, CPU: 3, MemoryMB: 1536, DiskMB: 20480}
	out := extraTemplate(&base.Template, size, "12", "", "ssh-ed25519 AAAA me")
	var parsed dyn.Template
	if err := xml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatal(err)
	}
	if got, _ := parsed.GetStr("VCPU"); got != "3" {
		t.Errorf("VCPU = %q", got)
	}
	disks := parsed.GetVectors("DISK")
	if len(disks) != 1 {
		t.Fatalf("want the template's disk copied once, got %d: %s", len(disks), out)
	}
	if id, _ := disks[0].GetStr("IMAGE_ID"); id != "77" {
		t.Errorf("IMAGE_ID = %q", id)
	}
	if sz, _ := disks[0].GetStr("SIZE"); sz != "20480" {
		t.Errorf("SIZE = %q", sz)
	}
	plain := extraTemplate(&base.Template, cloud.Size{CPU: 1, MemoryMB: 1024}, "12", "", "k")
	if strings.Contains(plain, "<DISK>") {
		t.Errorf("without a disk size the template's disk stays untouched: %s", plain)
	}
}

func TestMachineDiskSize(t *testing.T) {
	var v vm.VM
	load(t, "vm.xml", &v)
	if m := machine(&v, nil, "tenant", time.Now(), time.Time{}); m.DiskMB != 10240 {
		t.Errorf("disk: %d", m.DiskMB)
	}
}

func TestPersistentDiskIsKept(t *testing.T) {
	raw, _ := os.ReadFile("testdata/vm.xml")
	withImage := strings.Replace(string(raw), "<SIZE><![CDATA[10240]]></SIZE></DISK>", "<SIZE><![CDATA[10240]]></SIZE></DISK><DISK><DISK_ID><![CDATA[1]]></DISK_ID><IMAGE><![CDATA[app-data]]></IMAGE><PERSISTENT><![CDATA[YES]]></PERSISTENT><SIZE><![CDATA[81920]]></SIZE></DISK>", 1)
	var v vm.VM
	if err := xml.Unmarshal([]byte(withImage), &v); err != nil {
		t.Fatal(err)
	}
	m := machine(&v, nil, "tenant", time.Now(), time.Time{})
	if len(m.Disks) != 2 || m.Disks[0].Kept || !m.Disks[1].Kept || m.Disks[1].Name != "app-data" {
		t.Errorf("a persistent image is kept, the root clone is not: %+v", m.Disks)
	}
	if k := cloud.KeptDisks(m); len(k) != 1 || k[0] != "app-data" {
		t.Errorf("%v", k)
	}
}

func TestDisksAndHotplug(t *testing.T) {
	raw, _ := os.ReadFile("testdata/vm.xml")
	withData := strings.Replace(string(raw), "<SIZE><![CDATA[10240]]></SIZE></DISK>", "<SIZE><![CDATA[10240]]></SIZE><TARGET><![CDATA[vda]]></TARGET></DISK><DISK><DISK_ID><![CDATA[2]]></DISK_ID><SIZE><![CDATA[20480]]></SIZE><TARGET><![CDATA[vdb]]></TARGET><TYPE><![CDATA[fs]]></TYPE></DISK>", 1)
	var v vm.VM
	if err := xml.Unmarshal([]byte(withData), &v); err != nil {
		t.Fatal(err)
	}
	m := machine(&v, nil, "tenant", time.Now(), time.Time{})
	if len(m.Disks) != 2 {
		t.Fatalf("%+v", m.Disks)
	}
	root, data := m.Disks[0], m.Disks[1]
	if !root.Root || root.Removable || root.Device != "/dev/vda" || root.SizeMB != 10240 {
		t.Errorf("root: %+v", root)
	}
	if data.Root || !data.Removable || data.ID != "2" || data.Device != "/dev/vdb" || data.SizeMB != 20480 {
		t.Errorf("data: %+v", data)
	}
	if got := volatileDisk(20); got != `DISK=[TYPE="fs",SIZE="20480",DEV_PREFIX="vd"]` {
		t.Errorf("attach template: %s", got)
	}
	if status("ACTIVE", "HOTPLUG") != cloud.StatusRunning || status("ACTIVE", "HOTPLUG_PROLOG_POWEROFF") != cloud.StatusStopped {
		t.Error("attaching a disk keeps the machine running")
	}
	if busy("HOTPLUG") == "" || busy("RUNNING") != "" {
		t.Error("a hotplug marks the machine busy")
	}
}

func TestExtraTemplateFillsUserInputDefaults(t *testing.T) {
	var base tmpl.Template
	load(t, "template.xml", &base)
	out := extraTemplate(&base.Template, cloud.Size{CPU: 3, MemoryMB: 1536}, "12", "", "k")
	var parsed dyn.Template
	if err := xml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatal(err)
	}
	if got, _ := parsed.GetStr("VENDOR_ACCESS"); got != "NO" {
		t.Errorf("VENDOR_ACCESS = %q, want the input's default NO: %s", got, out)
	}
	if _, err := parsed.GetStr("EXTRA_USER"); err == nil {
		t.Errorf("an input without a default stays unset: %s", out)
	}
	if got, _ := parsed.GetStr("VCPU"); got != "3" {
		t.Errorf("VCPU = %q, the chosen size wins over the input's default", got)
	}
	if n := strings.Count(out, "<MEMORY>"); n != 1 {
		t.Errorf("MEMORY appears %d times: %s", n, out)
	}
}

func TestDiskQuotaIncludesDatastoreQuota(t *testing.T) {
	group := shared.QuotasList{
		VM:        []shared.VMQuota{{CPU: 8, Memory: 8192, VMs: -2, SystemDiskSize: -2}},
		Datastore: []shared.DatastoreQuota{{ID: 100, Size: 409600, SizeUsed: 358400}},
	}
	user := shared.QuotasList{
		VM:        []shared.VMQuota{{CPU: -1, Memory: -1, VMs: -1, SystemDiskSize: -1}},
		Datastore: []shared.DatastoreQuota{{ID: 100, Size: -1, SizeUsed: 358400}},
	}
	q := combineQuota(user, shared.QuotasList{}, group, shared.QuotasList{})
	if q.DiskMB.Unlimited || q.DiskMB.Max != 409600 || q.DiskMB.Used != 358400 {
		t.Errorf("disk should come from the group's datastore quota: %+v", q.DiskMB)
	}

	defaults := shared.QuotasList{Datastore: []shared.DatastoreQuota{{ID: 100, Size: 102400}}}
	q = combineQuota(user, defaults, shared.QuotasList{}, shared.QuotasList{})
	if q.DiskMB.Max != 102400 {
		t.Errorf("-1 on a datastore takes that datastore's default: %+v", q.DiskMB)
	}
}

func TestRestorePointsAndSnapshotStates(t *testing.T) {
	raw, _ := os.ReadFile("testdata/vm.xml")
	snaps := `<SNAPSHOTS><ALLOW_ORPHANS><![CDATA[NO]]></ALLOW_ORPHANS><CURRENT_BASE><![CDATA[-1]]></CURRENT_BASE><DISK_ID><![CDATA[0]]></DISK_ID><NEXT_SNAPSHOT><![CDATA[2]]></NEXT_SNAPSHOT><SNAPSHOT><DATE><![CDATA[1764100000]]></DATE><ID><![CDATA[1]]></ID><NAME><![CDATA[before-upgrade]]></NAME><PARENT><![CDATA[-1]]></PARENT><SIZE><![CDATA[10240]]></SIZE></SNAPSHOT></SNAPSHOTS><SNAPSHOTS><DISK_ID><![CDATA[7]]></DISK_ID><SNAPSHOT><DATE><![CDATA[1764100000]]></DATE><ID><![CDATA[0]]></ID><NAME><![CDATA[other-disk]]></NAME></SNAPSHOT></SNAPSHOTS>`
	withSnaps := strings.Replace(string(raw), "</VM>", snaps+"</VM>", 1)
	var v vm.VM
	if err := xml.Unmarshal([]byte(withSnaps), &v); err != nil {
		t.Fatal(err)
	}
	m := machine(&v, nil, "tenant", time.Now(), time.Time{})
	if len(m.RestorePoints) != 1 || m.RestorePoints[0].ID != "1" || m.RestorePoints[0].Name != "before-upgrade" || m.RestorePoints[0].Created.Unix() != 1764100000 {
		t.Errorf("only the root disk's snapshots are restore points: %+v", m.RestorePoints)
	}
	if m.RestorePointMB != m.Disks[0].SizeMB {
		t.Errorf("a restore point costs the root disk size: %d vs %d", m.RestorePointMB, m.Disks[0].SizeMB)
	}

	cases := map[string]struct {
		status cloud.Status
		busy   string
	}{
		"DISK_SNAPSHOT":                 {cloud.StatusRunning, "Saving a restore point"},
		"DISK_SNAPSHOT_DELETE":          {cloud.StatusRunning, "Deleting a restore point"},
		"DISK_SNAPSHOT_POWEROFF":        {cloud.StatusStopped, "Saving a restore point"},
		"DISK_SNAPSHOT_REVERT_POWEROFF": {cloud.StatusStopped, "Restoring"},
		"DISK_SNAPSHOT_DELETE_POWEROFF": {cloud.StatusStopped, "Deleting a restore point"},
	}
	for lcm, want := range cases {
		if got := status("ACTIVE", lcm); got != want.status {
			t.Errorf("status(%s) = %s, want %s", lcm, got, want.status)
		}
		if got := busy(lcm); got != want.busy {
			t.Errorf("busy(%s) = %q, want %q", lcm, got, want.busy)
		}
	}
}

func TestSavedTemplate(t *testing.T) {
	var base tmpl.Template
	load(t, "template.xml", &base)
	out := savedTemplate(&base.Template, "web-golden", "web-1", 91, 2, 1536)
	var parsed dyn.Template
	if err := xml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("not valid XML: %v\n%s", err, out)
	}
	for k, want := range map[string]string{"NAME": "web-golden", "CPU": "2", "VCPU": "2", "MEMORY": "1536", "DESCRIPTION": "Saved from web-1", savedFromKey: "web-1"} {
		if got, _ := parsed.GetStr(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if n := strings.Count(out, "<CPU>"); n != 1 {
		t.Errorf("CPU appears %d times", n)
	}
	disks := parsed.GetVectors("DISK")
	if len(disks) != 1 {
		t.Fatalf("disks: %s", out)
	}
	if id, _ := disks[0].GetStr("IMAGE_ID"); id != "91" {
		t.Errorf("the disk points at the saved image: %q", id)
	}
	if got, _ := parsed.GetStrFromVec("CONTEXT", "START_SCRIPT"); !strings.Contains(got, `echo "hello" > /tmp/x`) || !strings.Contains(got, "<done>") {
		t.Errorf("the context is copied with its special characters intact: %q", got)
	}
	if got, _ := parsed.GetStrFromVec("USER_INPUTS", "VENDOR_ACCESS"); !strings.HasPrefix(got, "O|boolean") {
		t.Errorf("user inputs are kept: %q", got)
	}

	var saved tmpl.Template
	saved.ID, saved.Name, saved.UName = 300, "web-golden", "tenant"
	if err := xml.Unmarshal([]byte(out), &saved.Template); err != nil {
		t.Fatal(err)
	}
	imgs := images(&tmpl.Pool{Templates: []tmpl.Template{saved}}, map[int]diskImage{91: {sizeMB: 10240, state: "LOCKED"}}, "tenant")
	if imgs[0].SavedFrom != "web-1" || !imgs[0].Deletable || imgs[0].SizeMB != 10240 || imgs[0].Usable {
		t.Errorf("a saved image that is still being copied: %+v", imgs[0])
	}
	imgs = images(&tmpl.Pool{Templates: []tmpl.Template{saved}}, map[int]diskImage{91: {sizeMB: 10240, state: "READY"}}, "someone-else")
	if imgs[0].Deletable || !imgs[0].Usable {
		t.Errorf("someone else's saved image is usable but not deletable here: %+v", imgs[0])
	}
}

func TestImportedTemplate(t *testing.T) {
	img := importImageTemplate("noble", "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img?a=1&b=<2>")
	var it dyn.Template
	if err := xml.Unmarshal([]byte(img), &it); err != nil {
		t.Fatalf("%v\n%s", err, img)
	}
	if p, _ := it.GetStr("PATH"); p != "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img?a=1&b=<2>" {
		t.Errorf("PATH survives escaping: %q", p)
	}
	if v, _ := it.GetStr("PERSISTENT"); v != "NO" {
		t.Errorf("PERSISTENT = %q", v)
	}
	out := importedTemplate("noble", "https://example.net/x.img", "ubuntu", 42)
	var parsed dyn.Template
	if err := xml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if id, _ := parsed.GetStrFromVec("DISK", "IMAGE_ID"); id != "42" {
		t.Errorf("disk %q", id)
	}
	for k, want := range map[string]string{"USERNAME": "ubuntu", "REPORT_READY": "NO", "NETWORK": "YES"} {
		if got, _ := parsed.GetStrFromVec("CONTEXT", k); got != want {
			t.Errorf("CONTEXT %s = %q, want %q", k, got, want)
		}
	}
	var tpl tmpl.Template
	tpl.ID, tpl.Name, tpl.UName = 400, "noble", "tenant"
	xml.Unmarshal([]byte(out), &tpl.Template)
	imgs := images(&tmpl.Pool{Templates: []tmpl.Template{tpl}}, map[int]diskImage{42: {sizeMB: 3584, state: "LOCKED"}}, "tenant")
	if imgs[0].ImportedFrom != "https://example.net/x.img" || !imgs[0].Deletable || imgs[0].Usable || !strings.Contains(imgs[0].Problem, "downloading") || imgs[0].User != "ubuntu" {
		t.Errorf("an imported image that is still downloading: %+v", imgs[0])
	}
	ctxOut := extraTemplate(&tpl.Template, cloud.Size{CPU: 1, MemoryMB: 1024}, "0", "", "k")
	if strings.Contains(ctxOut, "<TOKEN>") {
		t.Errorf("an imported image says it can't report READY, so Lodger doesn't ask for it: %s", ctxOut)
	}
}
