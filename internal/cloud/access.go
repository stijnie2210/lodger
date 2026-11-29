package cloud

import (
	"fmt"
	"net/netip"
	"regexp"
)

type Access struct {
	Ready   bool   `json:"ready"`
	Command string `json:"command,omitempty"`
	Reach   Reach  `json:"reach"`
	Hint    string `json:"hint"`
}

func ReachOf(ip string) Reach {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ReachNone
	}
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || isSharedAddressSpace(addr) {
		return ReachPrivate
	}
	if addr.IsGlobalUnicast() {
		return ReachPublic
	}
	return ReachNone
}

var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

func isSharedAddressSpace(addr netip.Addr) bool {
	return addr.Is4() && sharedAddressSpace.Contains(addr)
}

func BestAddress(addrs []Address) (Address, bool) {
	var best Address
	found := false
	score := func(a Address) int {
		s := 0
		if a.Reach == ReachPublic {
			s += 4
		}
		if a.Reach == ReachPrivate {
			s += 2
		}
		if a.Version == 4 {
			s++
		}
		return s
	}
	for _, a := range addrs {
		if a.Reach == ReachNone {
			continue
		}
		if !found || score(a) > score(best) {
			best = a
			found = true
		}
	}
	return best, found
}

func stoppedHint(m Machine) string {
	if len(m.Disks) > 1 {
		return "This machine is stopped. Start it to connect again; its disks are kept."
	}
	return "This machine is stopped. Start it to connect again; its disk is kept."
}

var loginPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)

func commandSafe(user, ip string) bool {
	addr, err := netip.ParseAddr(ip)
	return err == nil && addr.Zone() == "" && addr.String() == ip && loginPattern.MatchString(user)
}

const unsafeCommandHint = "This machine's login name or address contains characters Lodger won't put in a command you copy. Check the machine's settings with whoever made it."

func AccessFor(m Machine) Access {
	addr, ok := BestAddress(m.Addresses)
	if m.Status == StatusStopped || m.Status == StatusStopping {
		a := Access{Reach: ReachNone, Hint: stoppedHint(m)}
		if ok {
			a.Reach = addr.Reach
		}
		return a
	}
	if !ok {
		return Access{Reach: ReachNone, Hint: "This machine has no IP address yet. If it stays this way, its network hands out no addresses."}
	}
	user := m.User
	if user == "" {
		user = "root"
	}
	if !commandSafe(user, addr.IP) {
		return Access{Reach: addr.Reach, Hint: unsafeCommandHint}
	}
	a := Access{
		Command: fmt.Sprintf("ssh %s@%s", user, addr.IP),
		Reach:   addr.Reach,
	}
	switch addr.Reach {
	case ReachPublic:
		a.Hint = "Reachable from the internet, as long as no firewall in front of it blocks port 22."
	case ReachPrivate:
		a.Hint = fmt.Sprintf("%s is a private address. Connect through your VPN or a jump host on network %s.", addr.IP, addr.Network)
	}
	a.Ready = m.Status == StatusRunning
	if !a.Ready {
		a.Hint = "The address is reserved. You can connect once the machine is running and has booted. " + a.Hint
	}
	return a
}
