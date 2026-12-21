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
	"github.com/prydin/emu6502/charset"
	"github.com/prydin/emu6502/cia"
	"github.com/prydin/emu6502/core"
	"github.com/prydin/emu6502/drive"
	"github.com/prydin/emu6502/keyboard"
	"github.com/prydin/emu6502/sid"
	vic_ii "github.com/prydin/emu6502/vic-ii"
)

type Commodore64 struct {
	Cpu      core.CPU
	Vic      vic_ii.VicII
	Sid      *sid.SID
	Bus      core.Bus
	Keyboard *keyboard.Keyboard
	Tape     TapeDeck
	Serial   drive.SerialBus
	Drive    *drive.Drive // Nil unless a drive is attached
}

// romOverRAM is a ROM sharing its addresses with RAM. Only reads see the ROM.
type romOverRAM struct {
	rom core.AddressSpace
	ram core.AddressSpace
}

func (r *romOverRAM) ReadByte(addr uint16) uint8 {
	return r.rom.ReadByte(addr)
}

func (r *romOverRAM) WriteByte(addr uint16, data uint8) {
	r.ram.WriteByte(addr, data)
}

func (c *Commodore64) Clock() {
	c.Vic.Clock()
}

func (c *Commodore64) Init(screen vic_ii.Raster, dimensions vic_ii.ScreenDimensions) error {
	// Create components
	c.Cpu = core.CPU{}
	c.Vic = vic_ii.VicII{}
	c.Bus = core.Bus{}
	vbus := core.Bus{}
	c.Bus.ConnectClockablePh1(&c.Cpu)
	colorRam := core.MakeRAM(1024)
	c.Cpu.Init(&c.Bus)
	c.Vic.Init(&vbus, &c.Bus, colorRam, screen, dimensions)

	// Load ROMs
	var err error
	basic, err := core.LoadROM("roms/basic.901226-01.bin")
	if err != nil {
		return err
	}
	kernal, err := core.LoadROM("roms/kernal.901227-02.bin")
	if err != nil {
		return err
	}

	ram0 := core.MakeRAM(40960) // Main RAM
	ram1 := core.MakeRAM(8192)  // High RAM
	ram2 := core.MakeRAM(8192)  // Banked RAM
	ram3 := core.MakeRAM(4096)  // Banked RAM
	ram4 := core.MakeRAM(8192)  // Banked RAM

	cia1 := cia.CIA{}
	cia1.Init(&c.Bus)
	cia1.PortA.PullUps = 0xff
	cia1.PortB.PullUps = 0xff
	c.Bus.ConnectClockablePh1(&cia1)
	cia2 := cia.CIA{}
	cia2.InitNMI(&c.Bus)
	cia2.PortA.PullUps = 0xff
	cia2.PortA.OnOutput = func(pins uint8) {
		c.Vic.SetBank(^pins & 0x03) // The two lowest bits select the VIC bank, but are inverted
		// Bits 3-5 pull ATN, CLK and DATA on the serial bus low
		c.Serial.SetHost(pins&0x08 != 0, pins&0x10 != 0, pins&0x20 != 0)
	}
	// CLK and DATA are read on bits 6 and 7
	c.Serial.OnChange = func(clk, data bool) {
		in := uint8(0x3f)
		if clk {
			in |= 0x40
		}
		if data {
			in |= 0x80
		}
		cia2.PortA.SetInputs(in)
	}
	c.Serial.Update()
	c.Bus.ConnectClockablePh1(&cia2)
	c.Bus.ConnectClockablePh1(&c.Serial) // Must come after the CPU

	c.Sid = sid.New(sid.MOS6581)
	c.Bus.ConnectClockablePh1(c.Sid)

	io := core.NewPagedSpace([]core.AddressSpace{
		&c.Vic,           // D000
		&c.Vic,           // D100
		&c.Vic,           // D200
		&c.Vic,           // D300
		c.Sid,            // D400
		c.Sid,            // D500
		c.Sid,            // D600
		c.Sid,            // D700
		colorRam.Page(0), // D800
		colorRam.Page(1), // D900
		colorRam.Page(2), // DA00
		colorRam.Page(3), // DB00
		&cia1,            // DC00
		&cia2,            // DD00
	})

	// Writing to an address occupied by a ROM goes to the RAM below it
	basicBank := &romOverRAM{basic, ram2}
	charBank := &romOverRAM{&charset.CharacterROM, ram3}
	kernalBank := &romOverRAM{kernal, ram4}

	// Set up the main system Bus
	switcher := core.NewBankSwitcher([][]core.AddressSpace{
		{ram2, ram2, ram2, basicBank, ram2, ram2, ram2, basicBank},
		{ram3, charBank, charBank, charBank, ram3, io, io, io},
		{ram4, ram4, kernalBank, kernalBank, ram4, ram4, kernalBank, kernalBank},
	})
	switcher.Switch(7)

	// The tape drive is connected to the CPU port, except for the signal from the tape
	c.Tape = TapeDeck{}
	c.Tape.init(&c.Cpu, &c.Bus)
	c.Tape.OnPulse = cia1.PulseFlag
	c.Bus.ConnectClockablePh1(&c.Tape)
	c.Bus.SetPort(&core.ProcessorPort{
		PullDown: func() uint8 {
			if c.Tape.IsPlaying() {
				return 0x10
			}
			return 0
		},
		OnChange: func(pins uint8) {
			switcher.Switch(int(pins & 0x07))
			c.Tape.SetMotor(pins&portMotorOff == 0)
		},
	})

	c.Bus.Connect(ram0, 0x0000, 0x9fff) // Main RAM
	c.Bus.Connect(ram1, 0xc000, 0xcfff) // High RAM
	c.Bus.Connect(switcher.GetBank(0), 0xa000, 0xbfff)
	c.Bus.Connect(switcher.GetBank(1), 0xd000, 0xdfff)
	c.Bus.Connect(switcher.GetBank(2), 0xe000, 0xffff)

	// The VIC sees the lower four bits of whatever the CPU is reading when it accesses the color RAM
	// without owning the bus. That's nearly always the next opcode. Never read from I/O here, since
	// that may have side effects.
	c.Vic.CPUDataBus = func() uint8 {
		if pc := c.Cpu.PC(); pc&0xf000 != 0xd000 {
			return c.Bus.ReadByte(pc)
		}
		return 0xff
	}

	// Connect peripherals
	c.Keyboard = &keyboard.Keyboard{}
	c.Keyboard.Init(&cia1)
	c.Bus.ConnectClockablePh1(c.Keyboard)

	// Set up the Vic-II Bus
	vbus.Connect(ram0, 0x0000, 0x9fff)
	vbus.Connect(ram1, 0xc000, 0xcfff)
	vbus.Connect(ram2, 0xa000, 0xbfff)
	vbus.Connect(ram3, 0xd000, 0xdfff)
	vbus.Connect(ram4, 0xe000, 0xffff)

	// Overlay character ROM on top of RAM
	vbus.Connect(&charset.CharacterROM, 0x1000, 0x1fff)
	vbus.Connect(&charset.CharacterROM, 0x9000, 0x9fff)
	return nil
}
