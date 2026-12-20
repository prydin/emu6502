/*
 * Copyright (c) 2021 Pontus Rydin
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy of this
 * software and associated documentation files (the "Software"), to deal in the Software
 * without restriction, including without limitation the rights to use, copy, modify, merge,
 * publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons
 * to whom the Software is furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all copies or
 * substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL
 * THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR
 * OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE,
 * ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR
 * OTHER DEALINGS IN THE SOFTWARE.
 */

package tape

// This is the format used by the LOAD and SAVE commands. There are three pulse lengths and everything
// is made out of pairs of pulses:
//
//   short, medium: 0      medium, short: 1
//   long, medium:  Start of a byte. Followed by eight bits, lowest first, and odd parity
//   long, short:   End of data
//
// A block starts with a leader of short pulses and a countdown from 9 to 1. After the data comes a
// checksum. Everything is then repeated with the high bit in the countdown cleared, so that errors
// can be corrected.
//
// A program consists of two blocks: A header with the name and addresses and one with the program itself.

const (
	shortPulse  = 384
	mediumPulse = 528
	longPulse   = 688

	headerLeader = 0x6a00
	dataLeader   = 0x1a00
	repeatLeader = 0x4f
	trailer      = 0x4e
	pause        = 330000 // Between blocks

	countdownLength = 9

	// The second copy of a block must start within this many pulses after the first one. The gap is
	// normally short, but some tapes have a leader in between.
	maxRepeatGap = 20000
	firstCopy    = 0x80 // Set in the countdown of the first copy
)

// HeaderSize is the size of all header blocks as well as the blocks in data files
const HeaderSize = 192

// Types of headers, stored in the first byte
const (
	HeaderRelocatable = 1 // Normally a BASIC program
	HeaderData        = 2 // Not a header, but a block in a data file
	HeaderAbsolute    = 3 // Always loaded to the address it was saved from
	HeaderDataFile    = 4
	HeaderEndOfTape   = 5
)

const basicStart = 0x0801

// Block is a decoded block
type Block struct {
	Data  []byte
	Valid bool // No errors left after correction
	Sync  int  // Position of the first pulse after the leader
	End   int  // Position of the first pulse after the block
}

// IsHeader returns true if this block is the beginning of a file. Some tapes have a few extra bytes
// in the header, which the KERNAL ignores.
func (b *Block) IsHeader() bool {
	if len(b.Data) < HeaderSize {
		return false
	}
	t := b.Data[0]
	return t == HeaderRelocatable || t == HeaderAbsolute || t == HeaderDataFile
}

// EncodeProgram records a program at the end of a list of pulses
func EncodeProgram(pulses []int, p Program) []int {
	kind := uint8(HeaderAbsolute)
	if p.Start == basicStart {
		kind = HeaderRelocatable
	}
	pulses = EncodeBlock(pulses, makeHeader(kind, p.Name, p.Start, p.Start+uint16(len(p.Data))), headerLeader)
	return EncodeBlock(pulses, p.Data, dataLeader)
}

func encodeEndOfTape(pulses []int) []int {
	return EncodeBlock(pulses, makeHeader(HeaderEndOfTape, "", 0, 0), dataLeader)
}

func makeHeader(kind uint8, name string, start, end uint16) []byte {
	h := make([]byte, HeaderSize)
	for i := range h {
		h[i] = ' '
	}
	copy(h, []byte{kind, uint8(start), uint8(start >> 8), uint8(end), uint8(end >> 8)})
	SetHeaderName(h, name)
	return h
}

// SetHeaderName changes the file name in a header
func SetHeaderName(header []byte, name string) {
	field := header[5:21]
	for i := range field {
		field[i] = ' '
	}
	copy(field, name)
}

// EncodeBlock records a block, including both copies, at the end of a list of pulses
func EncodeBlock(pulses []int, data []byte, leader int) []int {
	checksum := uint8(0)
	for _, b := range data {
		checksum ^= b
	}
	for _, high := range []uint8{firstCopy, 0} {
		pulses = appendShort(pulses, leader)
		for i := uint8(countdownLength); i > 0; i-- {
			pulses = encodeByte(pulses, i|high)
		}
		for _, b := range data {
			pulses = encodeByte(pulses, b)
		}
		pulses = encodeByte(pulses, checksum)
		pulses = append(pulses, longPulse, shortPulse)
		leader = repeatLeader
	}
	return append(appendShort(pulses, trailer), pause)
}

func appendShort(pulses []int, n int) []int {
	for i := 0; i < n; i++ {
		pulses = append(pulses, shortPulse)
	}
	return pulses
}

func encodeByte(pulses []int, b uint8) []int {
	pulses = append(pulses, longPulse, mediumPulse)
	parity := uint8(1)
	for i := 0; i < 9; i++ {
		bit := b & 1
		b >>= 1
		if i == 8 {
			bit = parity
		}
		parity ^= bit
		if bit == 0 {
			pulses = append(pulses, shortPulse, mediumPulse)
		} else {
			pulses = append(pulses, mediumPulse, shortPulse)
		}
	}
	return pulses
}

// Pulses shorter or longer than this can't be part of a leader
const (
	minLeaderPulse = 250
	maxLeaderPulse = 520
	minLeader      = 32
)

// decode finds all blocks in the standard format
func decode(pulses []int) (blocks []Block) {
	for pos := 0; ; {
		first, ok := decodeCopy(pulses, pos)
		if !ok {
			return blocks
		}
		block := Block{Data: first.data, Sync: first.sync, End: first.end}
		if first.first {
			// The second copy should follow right after the first one
			if second, ok := decodeCopy(pulses, first.end); ok && !second.first && second.sync-first.end < maxRepeatGap &&
				len(second.data) == len(first.data) {
				block.End = second.end
				first.repair(&second)
				block.Data = first.data
			}
		}
		block.Data, block.Valid = first.verify()
		blocks = append(blocks, block)
		pos = block.End
	}
}

// blockCopy is one of the two copies of a block
type blockCopy struct {
	first     bool   // This is the first copy
	data      []byte // Including the checksum
	bad       []bool // Bytes with errors
	complete  bool   // The end marker was found
	sync, end int
}

// repair fills in bad bytes from the other copy
func (c *blockCopy) repair(other *blockCopy) {
	if !c.complete && other.complete {
		*c, other = blockCopy{c.first, other.data, other.bad, true, c.sync, other.end}, c
	}
	for i, bad := range c.bad {
		if bad && i < len(other.bad) && !other.bad[i] {
			c.data[i] = other.data[i]
			c.bad[i] = false
		}
	}
}

// verify returns the data without the checksum and whether it's correct
func (c *blockCopy) verify() ([]byte, bool) {
	if len(c.data) < 2 {
		return nil, false
	}
	sum := uint8(0)
	valid := c.complete
	for i, b := range c.data {
		sum ^= b
		valid = valid && !c.bad[i]
	}
	return c.data[:len(c.data)-1], valid && sum == 0
}

// decodeCopy finds the next copy of a block
func decodeCopy(pulses []int, pos int) (blockCopy, bool) {
	count, average := 0, 0.0
	for ; pos < len(pulses); pos++ {
		p := float64(pulses[pos])
		if p >= minLeaderPulse && p <= maxLeaderPulse && (count == 0 || p < average*1.18 && p > average*0.82) {
			// Use a moving average to follow changes in speed
			if count < 50 {
				count++
			}
			average += (p - average) / float64(count)
			continue
		}
		if count >= minLeader {
			if c, ok := readCopy(pulses, pos, average); ok {
				return c, true
			}
		}
		count, average = 0, 0
	}
	return blockCopy{}, false
}

func readCopy(pulses []int, pos int, short float64) (blockCopy, bool) {
	r := reader{pulses, pos, short}
	c := blockCopy{sync: pos}

	// The countdown tells which one of the copies this is
	matches, firsts := 0, 0
	for i := uint8(countdownLength); i > 0; i-- {
		b, _, result := r.readByte()
		if result != byteFound {
			return c, false
		}
		if b&0x7f == i {
			matches++
		}
		if b&firstCopy != 0 {
			firsts++
		}
	}
	if matches < 6 {
		return c, false
	}
	c.first = firsts > countdownLength/2
	for {
		b, bad, result := r.readByte()
		if result != byteFound {
			c.complete = result == endMarker
			c.end = r.pos
			return c, true
		}
		c.data = append(c.data, b)
		c.bad = append(c.bad, bad)
	}
}

// reader splits pulses into bytes
type reader struct {
	pulses []int
	pos    int
	short  float64 // Length of a short pulse on this tape
}

const (
	byteFound = iota
	endMarker
	noMarker
)

// next returns 0 for a short pulse, 1 for medium, 2 for long and 3 for anything else
func (r *reader) next() int {
	if r.pos >= len(r.pulses) {
		return 3
	}
	length := float64(r.pulses[r.pos]) / r.short
	r.pos++
	switch {
	case length < 0.5:
		return 3
	case length < 1.19:
		return 0
	case length < 1.58:
		return 1
	case length < 2.5:
		return 2
	}
	return 3
}

// readByte returns a byte, whether it's bad and what kind of marker it started with
func (r *reader) readByte() (uint8, bool, int) {
	start := r.pos
	if r.next() != 2 {
		r.pos = start
		return 0, true, noMarker
	}
	switch r.next() {
	case 0:
		return 0, false, endMarker
	case 1:
	default:
		r.pos = start
		return 0, true, noMarker
	}
	value, parity, bad := 0, 0, false
	for i := uint(0); i < 9; i++ {
		a, b := r.next(), r.next()
		bit := 0
		switch {
		case a == 0 && b == 1:
		case a == 1 && b == 0:
			bit = 1
		default:
			bad = true
		}
		value |= bit << i
		parity ^= bit
	}
	return uint8(value), bad || parity == 0, byteFound
}
