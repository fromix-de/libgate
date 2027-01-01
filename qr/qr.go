// Package qr encodes short texts as QR codes (ISO/IEC 18004): byte mode,
// error correction level M, versions 1 to 10, which hold up to 213 bytes.
package qr

import (
	"errors"
	"strconv"
	"strings"
)

// ErrTooLong is returned for a text that does not fit into version 10.
var ErrTooLong = errors.New("text too long for a QR code")

// layout describes a version at level M: the error correction codewords of
// each block, the data codewords of the blocks and the centres of the
// alignment patterns.
type layout struct {
	ecc    int
	blocks []int
	align  []int
}

var layouts = []layout{
	{10, []int{16}, nil},
	{16, []int{28}, []int{6, 18}},
	{26, []int{44}, []int{6, 22}},
	{18, []int{32, 32}, []int{6, 26}},
	{24, []int{43, 43}, []int{6, 30}},
	{16, []int{27, 27, 27, 27}, []int{6, 34}},
	{18, []int{31, 31, 31, 31}, []int{6, 22, 38}},
	{22, []int{38, 38, 39, 39}, []int{6, 24, 42}},
	{22, []int{36, 36, 36, 37, 37}, []int{6, 26, 46}},
	{26, []int{43, 43, 43, 43, 44}, []int{6, 28, 50}},
}

func (l layout) data() int {
	sum := 0
	for _, n := range l.blocks {
		sum += n
	}
	return sum
}

// Code is a QR code; dark modules are true.
type Code struct {
	size     int
	dark     [][]bool
	function [][]bool // modules that carry no data
}

// Encode returns the smallest code for text.
func Encode(text string) (*Code, error) {
	for i, l := range layouts {
		version := i + 1
		lengthBits := 8
		if version >= 10 {
			lengthBits = 16
		}
		if 4+lengthBits+8*len(text) > 8*l.data() {
			continue
		}
		code := newCode(version, l)
		code.place(codewords(text, lengthBits, l))
		code.mask()
		return code, nil
	}
	return nil, ErrTooLong
}

// codewords returns the data with padding and error correction, interleaved.
func codewords(text string, lengthBits int, l layout) []byte {
	var bits []bool
	add := func(value, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, value>>i&1 == 1)
		}
	}
	add(0b0100, 4) // byte mode
	add(len(text), lengthBits)
	for _, b := range []byte(text) {
		add(int(b), 8)
	}
	capacity := 8 * l.data()
	add(0, min(4, capacity-len(bits)))
	add(0, (8-len(bits)%8)%8)
	for pad := 0xEC; len(bits) < capacity; pad ^= 0xEC ^ 0x11 {
		add(pad, 8)
	}
	data := make([]byte, l.data())
	for i, bit := range bits {
		if bit {
			data[i/8] |= 0x80 >> (i % 8)
		}
	}

	generator := generator(l.ecc)
	var blocks, checks [][]byte
	for _, n := range l.blocks {
		blocks, checks = append(blocks, data[:n]), append(checks, remainder(data[:n], generator))
		data = data[n:]
	}
	var out []byte
	for i := range l.blocks[len(l.blocks)-1] { // the last block is the longest
		for _, block := range blocks {
			if i < len(block) {
				out = append(out, block[i])
			}
		}
	}
	for i := range l.ecc {
		for _, check := range checks {
			out = append(out, check[i])
		}
	}
	return out
}

// multiply multiplies in GF(2^8) with the polynomial 0x11D.
func multiply(a, b byte) byte {
	product := 0
	for i := 7; i >= 0; i-- {
		product = product<<1 ^ product>>7*0x11D
		product ^= int(b>>i&1) * int(a)
	}
	return byte(product)
}

// generator returns the Reed-Solomon generator polynomial without its
// leading coefficient.
func generator(degree int) []byte {
	out := make([]byte, degree)
	out[degree-1] = 1
	root := byte(1)
	for range degree {
		for i := range out {
			out[i] = multiply(out[i], root)
			if i+1 < degree {
				out[i] ^= out[i+1]
			}
		}
		root = multiply(root, 2)
	}
	return out
}

func remainder(data, generator []byte) []byte {
	out := make([]byte, len(generator))
	for _, b := range data {
		factor := b ^ out[0]
		copy(out, out[1:])
		out[len(out)-1] = 0
		for i, g := range generator {
			out[i] ^= multiply(g, factor)
		}
	}
	return out
}

func newCode(version int, l layout) *Code {
	size := 17 + 4*version
	c := &Code{size: size, dark: make([][]bool, size), function: make([][]bool, size)}
	for y := range size {
		c.dark[y], c.function[y] = make([]bool, size), make([]bool, size)
	}
	for i := range size {
		c.set(6, i, i%2 == 0)
		c.set(i, 6, i%2 == 0)
	}
	for _, centre := range [][2]int{{3, 3}, {size - 4, 3}, {3, size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				x, y := centre[0]+dx, centre[1]+dy
				if x >= 0 && x < size && y >= 0 && y < size {
					ring := max(abs(dx), abs(dy))
					c.set(x, y, ring != 2 && ring != 4)
				}
			}
		}
	}
	last := len(l.align) - 1
	for i, y := range l.align {
		for j, x := range l.align {
			if i == 0 && j == 0 || i == 0 && j == last || i == last && j == 0 {
				continue // finder patterns
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					c.set(x+dx, y+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	c.format(0) // reserves the modules
	if version >= 7 {
		c.version(version)
	}
	return c
}

func (c *Code) set(x, y int, dark bool) { c.dark[y][x], c.function[y][x] = dark, true }

// format writes level M and the mask on both places.
func (c *Code) format(mask int) {
	rest := mask // the bits of level M are 00
	for range 10 {
		rest = rest<<1 ^ rest>>9*0x537
	}
	bits := (mask<<10 | rest) ^ 0x5412
	bit := func(i int) bool { return bits>>i&1 == 1 }
	for i := range 6 {
		c.set(8, i, bit(i))
	}
	c.set(8, 7, bit(6))
	c.set(8, 8, bit(7))
	c.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		c.set(14-i, 8, bit(i))
	}
	for i := range 8 {
		c.set(c.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		c.set(8, c.size-15+i, bit(i))
	}
	c.set(8, c.size-8, true)
}

func (c *Code) version(version int) {
	rest := version
	for range 12 {
		rest = rest<<1 ^ rest>>11*0x1F25
	}
	bits := version<<12 | rest
	for i := range 18 {
		a, b := c.size-11+i%3, i/3
		c.set(a, b, bits>>i&1 == 1)
		c.set(b, a, bits>>i&1 == 1)
	}
}

// place writes the codewords in the zigzag of the standard.
func (c *Code) place(data []byte) {
	i := 0
	for right := c.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5 // the timing pattern
		}
		for step := range c.size {
			y := step
			if (right+1)&2 == 0 {
				y = c.size - 1 - step
			}
			for x := right; x >= right-1; x-- {
				if !c.function[y][x] && i < 8*len(data) {
					c.dark[y][x] = data[i/8]>>(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

var masks = []func(x, y int) bool{
	func(x, y int) bool { return (x+y)%2 == 0 },
	func(_, y int) bool { return y%2 == 0 },
	func(x, _ int) bool { return x%3 == 0 },
	func(x, y int) bool { return (x+y)%3 == 0 },
	func(x, y int) bool { return (x/3+y/2)%2 == 0 },
	func(x, y int) bool { return x*y%2+x*y%3 == 0 },
	func(x, y int) bool { return (x*y%2+x*y%3)%2 == 0 },
	func(x, y int) bool { return ((x+y)%2+x*y%3)%2 == 0 },
}

// mask applies the mask with the lowest penalty.
func (c *Code) mask() {
	best, lowest := 0, -1
	for i := range masks {
		c.apply(i)
		c.format(i)
		if penalty := c.penalty(); lowest < 0 || penalty < lowest {
			best, lowest = i, penalty
		}
		c.apply(i) // twice is none
	}
	c.apply(best)
	c.format(best)
}

func (c *Code) apply(mask int) {
	for y := range c.size {
		for x := range c.size {
			if !c.function[y][x] && masks[mask](x, y) {
				c.dark[y][x] = !c.dark[y][x]
			}
		}
	}
}

// penalty rates how hard the code is to read, by the four rules of the
// standard.
func (c *Code) penalty() int {
	total, dark := 0, 0
	line := func(at func(int) bool) {
		run := 0
		window := 0
		for i := range c.size {
			if i > 0 && at(i) == at(i-1) {
				run++
			} else {
				run = 1
			}
			if run == 5 {
				total += 3
			} else if run > 5 {
				total++
			}
			window = window << 1 & 0x7FF
			if at(i) {
				window |= 1
			}
			if i >= 10 && (window == 0b10111010000 || window == 0b00001011101) {
				total += 40
			}
		}
	}
	for i := range c.size {
		line(func(j int) bool { return c.dark[i][j] })
		line(func(j int) bool { return c.dark[j][i] })
		for j := range c.size {
			if c.dark[i][j] {
				dark++
			}
			if i > 0 && j > 0 && c.dark[i][j] == c.dark[i-1][j] && c.dark[i][j] == c.dark[i][j-1] && c.dark[i][j] == c.dark[i-1][j-1] {
				total += 3
			}
		}
	}
	modules := c.size * c.size
	return total + abs(dark*20-modules*10)/modules*10
}

func abs(n int) int { return max(n, -n) }

// quiet is the margin the standard demands, in modules.
const quiet = 4

// SVG returns the code as an image with label as its description. It has no
// inline style, so that a strict content security policy allows it. label
// must not contain characters with a meaning in XML.
func (c *Code) SVG(label string) string {
	var path strings.Builder
	for y, row := range c.dark {
		for x := 0; x < c.size; x++ {
			if !row[x] {
				continue
			}
			start := x
			for x+1 < c.size && row[x+1] {
				x++
			}
			n := strconv.Itoa(x - start + 1)
			path.WriteString("M" + strconv.Itoa(start+quiet) + " " + strconv.Itoa(y+quiet) + "h" + n + "v1h-" + n + "z")
		}
	}
	side := strconv.Itoa(c.size + 2*quiet)
	return `<svg xmlns="http://www.w3.org/2000/svg" class="qr" role="img" aria-label="` + label + `" viewBox="0 0 ` + side + " " + side +
		`" shape-rendering="crispEdges"><rect width="` + side + `" height="` + side + `" fill="#fff"/><path fill="#000" d="` + path.String() + `"/></svg>`
}
