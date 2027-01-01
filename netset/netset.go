// Package netset computes with sets of addresses, written as lists of
// networks. A single address is a network with the full prefix length.
package netset

import (
	"cmp"
	"net/netip"
	"slices"
)

// Host returns the network that contains only address.
func Host(address netip.Addr) netip.Prefix { return netip.PrefixFrom(address, address.BitLen()) }

// String writes a network; one of a single address without prefix length.
func String(network netip.Prefix) string {
	if network.IsSingleIP() {
		return network.Addr().String()
	}
	return network.String()
}

// Contains reports whether address belongs to the set.
func Contains(set []netip.Prefix, address netip.Addr) bool {
	return slices.ContainsFunc(set, func(p netip.Prefix) bool { return p.Contains(address) })
}

// Reduce sorts the set and removes networks that another one covers. The
// argument is not changed.
func Reduce(set []netip.Prefix) []netip.Prefix {
	sorted := make([]netip.Prefix, 0, len(set))
	for _, p := range set {
		sorted = append(sorted, p.Masked())
	}
	slices.SortFunc(sorted, func(a, b netip.Prefix) int {
		return cmp.Or(a.Addr().Compare(b.Addr()), cmp.Compare(a.Bits(), b.Bits()))
	})
	// A covering network sorts before everything it covers, and two networks
	// overlap only if one covers the other.
	result := sorted[:0]
	for _, p := range sorted {
		if len(result) == 0 || !result[len(result)-1].Overlaps(p) {
			result = append(result, p)
		}
	}
	return result
}

// Subtract returns the addresses of set that are not in remove, as the
// fewest networks. The result is reduced.
func Subtract(set, remove []netip.Prefix) []netip.Prefix {
	remove = Reduce(remove)
	var result []netip.Prefix
	for _, p := range Reduce(set) {
		result = subtract(result, p, remove)
	}
	return result
}

func subtract(result []netip.Prefix, network netip.Prefix, remove []netip.Prefix) []netip.Prefix {
	var inside []netip.Prefix
	for _, r := range remove {
		if !r.Overlaps(network) {
			continue
		}
		if r.Bits() <= network.Bits() {
			return result
		}
		inside = append(inside, r)
	}
	if len(inside) == 0 {
		return append(result, network)
	}
	low, high := halves(network)
	return subtract(subtract(result, low, inside), high, inside)
}

// halves splits a network that has more than one address.
func halves(network netip.Prefix) (low, high netip.Prefix) {
	bits := network.Bits()
	low = netip.PrefixFrom(network.Addr(), bits+1)
	address := network.Addr().AsSlice()
	address[bits/8] |= 0x80 >> (bits % 8)
	upper, _ := netip.AddrFromSlice(address)
	return low, netip.PrefixFrom(upper, bits+1)
}
