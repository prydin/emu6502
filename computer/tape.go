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

package computer

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/prydin/emu6502/core"
	"github.com/prydin/emu6502/tape"
)

// Addresses in the KERNAL ROM
const (
	kernalPressPlay    = 0xf817 // Waits for the user to press play
	kernalReadTape     = 0xf84a // Reads a block from tape. All tape input ends up here
	kernalFoundDelay   = 0xe4e0 // Gives the user a few seconds to read the "FOUND" message
	kernalNamedSearch  = 0xf550 // The LOAD command has finished looking for a name...
	kernalAnySearch    = 0xf559 // ...or for any file
	kernalSearchReturn = 0xf731 // On the stack while looking for a file header
)

// Zero page variables used by the KERNAL
const (
	zpPort        = 0x01
	zpStatus      = 0x90
	zpVerify      = 0x93 // 0=load, 1=verify
	zpCurrent     = 0xac // Address of the byte being loaded
	zpEnd         = 0xae
	zpBuffer      = 0xb2 // Address of the tape buffer
	zpNameLength  = 0xb7
	zpName        = 0xbb
	zpMotorManual = 0xc0 // Zero if the interrupt routine should run the motor as soon as play is pressed
	zpStart       = 0xc1
)

// Bits in the status variable
const (
	statusShortBlock = 0x04
	statusLongBlock  = 0x08
	statusMismatch   = 0x10
)

// Motor control in the processor port. Low means on
const portMotorOff = 0x20

// If the next decoded block is this far away, there's something else before it. The longest leader
// normally used is about half of this.
const maxLeader = 60000

// TapeDeck connects the tape drive to the KERNAL. There are two ways of loading from tape. The native
// mode feeds the pulses from the tape to CIA 1 and lets the KERNAL figure out the rest. In fast mode,
// we replace the routine in the KERNAL reading a block from tape and do it instantly. Since everything
// else is still done by the KERNAL, it works just the same.
//
// Software coming with its own loader never calls the KERNAL, so it's always using the native mode.
type TapeDeck struct {
	tape.Drive
	Fast bool

	cpu    *core.CPU
	bus    *core.Bus
	folder string // Where to look for files that aren't on the tape. Empty to disable

	// Looking for a file. If we reach the end, we rewind and continue until we're back where we started.
	searching  bool
	searchFrom int
	rewound    bool
	notFound   bool
}

func (t *TapeDeck) init(cpu *core.CPU, bus *core.Bus) {
	t.cpu = cpu
	t.bus = bus
	cpu.SetTrap(kernalPressPlay, t.pressPlay)
	cpu.SetTrap(kernalReadTape, t.readBlock)
	cpu.SetTrap(kernalFoundDelay, t.foundDelay)
	cpu.SetTrap(kernalNamedSearch, t.searchDone)
	cpu.SetTrap(kernalAnySearch, t.searchDone)
}

// InsertFile loads a tape image. Files in the same folder can also be loaded by name in fast mode. If
// the path is a folder, the drive is left empty, but the files in there are still available.
func (t *TapeDeck) InsertFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		t.Insert(nil)
		t.folder = path
		return nil
	}
	cassette, err := tape.Load(path)
	if err != nil {
		return err
	}
	t.Insert(cassette)
	t.folder = filepath.Dir(path)
	return nil
}

// Insert puts a tape in the drive
func (t *TapeDeck) Insert(cassette *tape.Tape) {
	t.Drive.Insert(cassette)
	t.searching = false
}

// Rewind goes back to the beginning of the tape
func (t *TapeDeck) Rewind() {
	t.Seek(0)
	t.searching = false
}

// isKernalVisible checks that we're really about to execute the ROM routine and not something
// that happens to be in RAM at the same address
func (t *TapeDeck) isKernalVisible() bool {
	for i, b := range []uint8{0x20, 0x17, 0xf8, 0xb0, 0x1f, 0x78} {
		if t.bus.ReadByte(kernalReadTape+uint16(i)) != b {
			return false
		}
	}
	return true
}

// pressPlay saves the user from having to press play
func (t *TapeDeck) pressPlay() {
	if !t.isKernalVisible() {
		return
	}
	if t.Tape() != nil {
		t.Play()
	} else if t.Fast && t.folder != "" {
		// We may still find the file in the folder, so pretend that there's a tape
		t.cpu.SetFlag(core.FLAG_C, false)
		t.cpu.ReturnFromSubroutine()
	}
}

// searchDone makes the KERNAL report "file not found". Its normal reaction to the end of a tape is
// a rather confusing "device not present".
func (t *TapeDeck) searchDone() {
	if t.notFound && t.isKernalVisible() {
		t.cpu.SetFlag(core.FLAG_Z, false)
	}
	t.notFound = false
}

func (t *TapeDeck) foundDelay() {
	if t.Fast && t.isKernalVisible() {
		t.cpu.ReturnFromSubroutine()
	}
}

// readBlock is called when the KERNAL is about to read a block. If we don't do anything about it, the
// KERNAL will continue and read it from the tape drive.
func (t *TapeDeck) readBlock() {
	if !t.isKernalVisible() || t.Tape() == nil && (!t.Fast || t.folder == "") {
		return
	}
	var block *tape.Block
	var data []byte
	header := t.cpu.PeekReturnAddress() == kernalSearchReturn
	if header {
		block = t.findHeader()
		if block == nil && t.Fast {
			data = t.findInFolder()
			if data == nil && (t.Tape() == nil || len(t.Tape().Blocks) > 0) {
				// Tell the KERNAL that we've reached the end
				data = make([]byte, tape.HeaderSize)
				data[0] = tape.HeaderEndOfTape
				t.notFound = true
			}
		}
	} else {
		t.searching = false
		block = t.NextBlock()
		if block != nil && block.Sync-t.Position() > maxLeader {
			block = nil
		}
	}
	t.Play() // We may just have inserted a tape

	if !t.Fast {
		return
	}
	if data == nil {
		if block == nil || !block.Valid {
			return // Let the KERNAL give it a try
		}
		data = block.Data
		if header && len(data) > tape.HeaderSize {
			data = data[:tape.HeaderSize] // The KERNAL ignores anything beyond the header
		}
		t.Seek(block.End)
	}
	t.transfer(data)
}

// findHeader returns the header of the next file and rewinds the tape if needed. Returns nil if we've
// been through the entire tape.
func (t *TapeDeck) findHeader() *tape.Block {
	if !t.searching {
		t.searching = true
		t.searchFrom = t.Position()
		t.rewound = false
	}
	block := t.NextHeader()
	if block == nil && !t.rewound && t.Tape() != nil {
		before := t.Position()
		t.Seek(0)
		t.rewound = true
		if block = t.NextHeader(); block == nil {
			t.Seek(before) // No files at all
		}
	}
	if block == nil || t.rewound && block.Sync >= t.searchFrom {
		t.searching = false
		return nil
	}
	return block
}

// findInFolder looks for a file with the name given in the LOAD command, puts it in the drive and
// returns the first header on the tape.
func (t *TapeDeck) findInFolder() []byte {
	name := make([]byte, t.bus.ReadByte(zpNameLength))
	if t.folder == "" || len(name) == 0 {
		return nil
	}
	addr := t.readWord(zpName)
	for i := range name {
		name[i] = t.bus.ReadByte(addr + uint16(i))
	}

	// Compare with existing files instead of using the name to build a path. That way, there's no
	// risk of opening something outside the folder.
	files, err := os.ReadDir(t.folder)
	if err != nil {
		log.Printf("Tape: %s", err)
		return nil
	}
	for _, ext := range append([]string{""}, tape.Extensions...) {
		for _, file := range files {
			if !file.IsDir() && strings.EqualFold(file.Name(), string(name)+ext) && isTapeFile(file.Name()) {
				cassette, err := tape.Load(filepath.Join(t.folder, file.Name()))
				if err != nil {
					log.Printf("Tape: %s", err)
					return nil
				}
				t.Insert(cassette)
				block := t.NextHeader()
				if block == nil || !block.Valid {
					log.Printf("Tape: No readable files in %s", file.Name())
					return nil
				}
				log.Printf("Tape: Inserted %s", file.Name())
				t.Seek(block.End)

				// The name on the tape may be different, so make the KERNAL believe it's the right one
				header := append([]byte{}, block.Data...)
				tape.SetHeaderName(header, string(name))
				return header
			}
		}
	}
	return nil
}

func isTapeFile(name string) bool {
	for _, ext := range tape.Extensions {
		if strings.EqualFold(filepath.Ext(name), ext) {
			return true
		}
	}
	return false
}

// transfer does the KERNAL's job: Puts the data in memory (or compares it) and returns to the caller
func (t *TapeDeck) transfer(data []byte) {
	start, end := t.readWord(zpStart), t.readWord(zpEnd)
	verify := t.bus.ReadByte(zpVerify) != 0
	size := int(end - start)
	status := uint8(0)
	if len(data) < size {
		status |= statusShortBlock
		size = len(data)
	} else if len(data) > size {
		status |= statusLongBlock
	}
	for i, b := range data[:size] {
		addr := start + uint16(i)
		if !verify {
			t.bus.WriteByte(addr, b)
		} else if t.bus.ReadByte(addr) != b {
			status |= statusMismatch
		}
	}

	// Leave everything as if the tape had been played
	t.bus.WriteByte(zpStatus, t.bus.ReadByte(zpStatus)|status)
	t.bus.WriteByte(zpCurrent, uint8(end))
	t.bus.WriteByte(zpCurrent+1, uint8(end>>8))
	port := t.bus.ReadByte(zpPort)
	t.bus.WriteByte(zpMotorManual, port&^portMotorOff|0x01)
	t.bus.WriteByte(zpPort, port|portMotorOff)
	t.cpu.SetFlag(core.FLAG_I, false)
	t.cpu.SetFlag(core.FLAG_C, false) // Set if the stop key was pressed
	t.cpu.ReturnFromSubroutine()
}

func (t *TapeDeck) readWord(addr uint16) uint16 {
	return uint16(t.bus.ReadByte(addr)) | uint16(t.bus.ReadByte(addr+1))<<8
}
