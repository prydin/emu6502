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

// Package tape emulates cassettes and the tape drive they're played on
package tape

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/ioutil"
	"path/filepath"
	"strings"
)

// Tape is a cassette. It's a list of the times between the pulses in clock cycles, regardless of what
// kind of file it came from.
type Tape struct {
	Name   string
	Pulses []int
	Blocks []Block // Blocks recorded in the standard format that could be decoded
}

// Program is a file to put on a generated tape
type Program struct {
	Name  string
	Start uint16
	Data  []byte
}

// Extensions are the types of files we can load
var Extensions = []string{".tap", ".t64", ".prg"}

// New creates a tape from a list of pulses
func New(name string, pulses []int) *Tape {
	return &Tape{Name: name, Pulses: pulses, Blocks: decode(pulses)}
}

// FromPrograms records programs on a tape in the standard format
func FromPrograms(name string, programs ...Program) *Tape {
	var pulses []int
	for _, p := range programs {
		pulses = EncodeProgram(pulses, p)
	}
	return New(name, encodeEndOfTape(pulses))
}

// Load reads a TAP, T64 or PRG file
func Load(filename string) (*Tape, error) {
	content, err := ioutil.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	t, err := Parse(filepath.Base(filename), content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filename, err)
	}
	return t, nil
}

// Parse interprets the content of a file. The type is determined by the content if possible.
func Parse(name string, content []byte) (*Tape, error) {
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case strings.HasPrefix(string(content), tapSignature):
		pulses, err := parseTAP(content)
		if err != nil {
			return nil, err
		}
		return New(name, pulses), nil
	case ext == ".t64":
		programs, err := parseT64(content)
		if err != nil {
			return nil, err
		}
		return FromPrograms(name, programs...), nil
	case ext == ".prg":
		if len(content) < 3 {
			return nil, errors.New("file is too short to be a program")
		}
		p := Program{
			Name:  strings.ToUpper(strings.TrimSuffix(name, filepath.Ext(name))),
			Start: binary.LittleEndian.Uint16(content),
			Data:  content[2:],
		}
		if err := p.check(); err != nil {
			return nil, err
		}
		return FromPrograms(name, p), nil
	}
	return nil, errors.New("not a TAP, T64 or PRG file")
}

func (p *Program) check() error {
	if int(p.Start)+len(p.Data) > 0x10000 {
		return fmt.Errorf("program \"%s\" doesn't fit in memory", p.Name)
	}
	return nil
}

// TAP files: A 20 byte header followed by one byte per pulse
const (
	tapSignature  = "C64-TAPE-RAW"
	tapHeaderSize = 20
	tapUnit       = 8     // Cycles per unit
	tapLongPause  = 20000 // Version 0 files don't tell how long a long pause is
)

func parseTAP(content []byte) ([]int, error) {
	if len(content) < tapHeaderSize {
		return nil, errors.New("TAP file is too short")
	}
	version := content[12]
	if version > 1 {
		return nil, fmt.Errorf("version %d of the TAP format isn't supported", version)
	}
	size := binary.LittleEndian.Uint32(content[16:])
	data := content[tapHeaderSize:]
	if uint64(size) < uint64(len(data)) {
		data = data[:size]
	}
	pulses := make([]int, 0, len(data))
	for i := 0; i < len(data); i++ {
		switch {
		case data[i] != 0:
			pulses = append(pulses, int(data[i])*tapUnit)
		case version == 0:
			pulses = append(pulses, tapLongPause)
		case i+3 < len(data):
			// The exact number of cycles follows
			if n := int(data[i+1]) | int(data[i+2])<<8 | int(data[i+3])<<16; n > 0 {
				pulses = append(pulses, n)
			}
			i += 3
		default:
			i = len(data) // Truncated file
		}
	}
	if len(pulses) == 0 {
		return nil, errors.New("TAP file is empty")
	}
	return pulses, nil
}

// T64 files: A header, a directory and then the content of each program
const (
	t64HeaderSize = 64
	t64EntrySize  = 32
)

func parseT64(content []byte) ([]Program, error) {
	if len(content) < t64HeaderSize+t64EntrySize || string(content[:3]) != "C64" {
		return nil, errors.New("not a valid T64 file")
	}
	type entry struct {
		name       string
		start, end uint16
		offset     int
	}
	var entries []entry
	for i := 0; i < int(binary.LittleEndian.Uint16(content[0x22:])) || i == 0; i++ {
		pos := t64HeaderSize + i*t64EntrySize
		if pos+t64EntrySize > len(content) {
			break
		}
		e := content[pos : pos+t64EntrySize]
		offset := binary.LittleEndian.Uint32(e[8:])
		if e[0] != 1 || uint64(offset) >= uint64(len(content)) {
			continue // Unused or not a program
		}
		entries = append(entries, entry{
			name:   strings.TrimRight(string(e[16:32]), " \xa0\x00"),
			start:  binary.LittleEndian.Uint16(e[2:]),
			end:    binary.LittleEndian.Uint16(e[4:]),
			offset: int(offset),
		})
	}

	var programs []Program
	for _, e := range entries {
		// The end address is often wrong, so don't go beyond the next program or the end of the file
		available := len(content) - e.offset
		for _, other := range entries {
			if other.offset > e.offset && other.offset-e.offset < available {
				available = other.offset - e.offset
			}
		}
		if room := 0x10000 - int(e.start); available > room {
			available = room
		}
		size := int(e.end) - int(e.start)
		if size <= 0 || size > available || e.end == 0xc3c6 { // A common tool always wrote $C3C6
			size = available
		}
		programs = append(programs, Program{e.name, e.start, content[e.offset : e.offset+size]})
	}
	if len(programs) == 0 {
		return nil, errors.New("no programs found in T64 file")
	}
	return programs, nil
}
