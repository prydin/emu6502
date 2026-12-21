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

// Package drive emulates the Commodore 1541 disk drive. It's a computer of its own, with a 6502,
// 2 KB of RAM, 16 KB of ROM and two 6522 VIAs: one for the serial bus and one for the disk mechanics.
package drive

import (
	"fmt"

	"github.com/prydin/emu6502/core"
	"github.com/prydin/emu6502/via"
)

const (
	// ROMLow and ROMHigh are the two halves of the 1541 ROM, relative to the root of the project
	ROMLow  = "roms/1540-c000.325302-01.bin"
	ROMHigh = "roms/1541-e000.901229-05.bin"

	ClockRate    = 1000000 // The drive runs at 1 MHz
	HostClockPAL = 985248  // Clock rate of a PAL C64

	romHalfSize = 8192
)

type Drive struct {
	Cpu  core.CPU
	Bus  core.Bus
	Via1 via.VIA // Serial bus
	Via2 via.VIA // Disk mechanics
	ram  core.RAM

	// Serial bus
	device                  uint8
	serial                  *SerialBus
	dataOut, clkOut, atnAck bool // Outputs from VIA 1

	mechanics

	// Clock rates don't match exactly, so we count how far behind the drive is
	hostClock int
	debt      int
}

// openBus is what the CPU sees at unused addresses
type openBus struct{}

func (openBus) ReadByte(uint16) uint8 { return 0 }

func (openBus) WriteByte(uint16, uint8) {}

// New creates a drive with the ROM from two files
func New(romLow, romHigh string) (*Drive, error) {
	low, err := core.LoadROM(romLow)
	if err != nil {
		return nil, err
	}
	high, err := core.LoadROM(romHigh)
	if err != nil {
		return nil, err
	}
	if len(low.Bytes) != romHalfSize || len(high.Bytes) != romHalfSize {
		return nil, fmt.Errorf("the 1541 ROM files must be %d bytes each", romHalfSize)
	}
	rom := &core.ROM{Bytes: append(append([]byte{}, low.Bytes...), high.Bytes...)}

	d := &Drive{hostClock: HostClockPAL, device: 8}
	d.Cpu.Init(&d.Bus)
	d.Via1.Init(&d.Bus.NotIRQ)
	d.Via2.Init(&d.Bus.NotIRQ)

	// A13 and A14 aren't decoded, so RAM and I/O repeat every 8 KB. A14 isn't decoded for the ROM either.
	for base := uint16(0); base < 0x8000; base += 0x2000 {
		d.Bus.Connect(openBus{}, base, base+0x1fff)
		d.Bus.Connect(&d.ram, base, base+0x07ff)
		d.Bus.Connect(&d.Via1, base+0x1800, base+0x1bff)
		d.Bus.Connect(&d.Via2, base+0x1c00, base+0x1fff)
	}
	d.ram.Bytes = make([]byte, 0x0800)
	d.Bus.Connect(rom, 0x8000, 0xbfff)
	d.Bus.Connect(rom, 0xc000, 0xffff)

	d.Via1.PortB.OnOutput = func(pins uint8) {
		d.dataOut = pins&0x02 != 0
		d.clkOut = pins&0x08 != 0
		d.atnAck = pins&0x10 != 0
		if d.serial != nil {
			d.serial.update()
		}
	}
	d.mechanics.init(d)
	return d, nil
}

// SetHostClock sets the clock rate of the computer the drive is connected to
func (d *Drive) SetHostClock(hz int) {
	d.hostClock = hz
}

// Reset does what the reset line does
func (d *Drive) Reset() {
	d.Via1.Reset()
	d.Via2.Reset()
	d.Cpu.Reset()
}

// Clock advances the drive by one cycle of the host
func (d *Drive) Clock() {
	d.debt += ClockRate
	for d.debt >= d.hostClock {
		d.debt -= d.hostClock
		d.cycle()
	}
}

// cycle runs the drive for one of its own cycles
func (d *Drive) cycle() {
	d.Cpu.Clock()
	d.Via1.Clock()
	d.Via2.Clock()
	d.mechanics.clock()
}

// setBusInputs passes the levels of the serial bus lines to VIA 1. They're inverted on the way in,
// so a line pulled low reads as 1. PB5 and PB6 are jumpers setting the device number.
func (d *Drive) setBusInputs(atnLow, clkLow, dataLow bool) {
	in := (d.device - 8) << 5 & 0x60
	if dataLow {
		in |= 0x01
	}
	if clkLow {
		in |= 0x04
	}
	if atnLow {
		in |= 0x80
	}
	d.Via1.PortB.SetInputs(in)
	d.Via1.SetCA1(atnLow)
}
