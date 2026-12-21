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

// Package via emulates the MOS 6522 Versatile Interface Adapter, used in the 1541 disk drive
package via

import "github.com/prydin/emu6502/core"

// Registers
const (
	ORB   = 0x00 // Port B
	ORA   = 0x01 // Port A, with handshake
	DDRB  = 0x02
	DDRA  = 0x03
	T1CL  = 0x04 // Timer 1 counter. Reading the low byte clears the interrupt
	T1CH  = 0x05 // Writing starts timer 1
	T1LL  = 0x06 // Timer 1 latch
	T1LH  = 0x07
	T2CL  = 0x08 // Timer 2. Writing the low byte sets the latch
	T2CH  = 0x09 // Writing starts timer 2
	SR    = 0x0a // Shift register
	ACR   = 0x0b // Auxiliary control
	PCR   = 0x0c // Peripheral control: how CA1, CA2, CB1 and CB2 work
	IFR   = 0x0d // Interrupt flags
	IER   = 0x0e // Interrupt enable
	ORANH = 0x0f // Port A, without handshake
)

// Bits in IFR and IER
const (
	IntCA2 = 0x01
	IntCA1 = 0x02
	IntSR  = 0x04
	IntCB2 = 0x08
	IntCB1 = 0x10
	IntT2  = 0x20
	IntT1  = 0x40
	intAny = 0x80
)

// Bits in ACR
const (
	acrLatchA      = 0x01
	acrLatchB      = 0x02
	acrT2Count     = 0x20 // Timer 2 counts pulses on PB6
	acrT1Continous = 0x40
	acrT1PB7       = 0x80 // Timer 1 controls PB7
)

// Modes of CA2 and CB2, from bits 1-3 and 5-7 of PCR
const (
	modeInputNegative = iota
	modeIndependentNegative
	modeInputPositive
	modeIndependentPositive
	modeHandshake // Output low after an access to the port, high on an active edge on CA1/CB1
	modePulse     // Output low for one cycle after an access to the port
	modeLow
	modeHigh
)

type VIA struct {
	PortA Port
	PortB Port
	CA    Control
	CB    Control
	t1    timer
	t2    timer
	t1PB7 bool // Timer 1 output on PB7
	sr    uint8
	acr   uint8
	pcr   uint8
	ifr   uint8
	ier   uint8

	irqLine   *core.TriState
	irqActive bool
}

// Port is one of the two 8 bit ports
type Port struct {
	data  uint8 // Output register
	ddr   uint8 // 1 for output
	input uint8 // Level of the pins as driven from outside
	latch uint8 // Input latched on an active edge on CA1/CB1

	// OnOutput is called with the state of the pins when the output register or direction changes.
	// Pins used as inputs are high.
	OnOutput func(pins uint8)
}

// Control is a pair of control lines, CA1 and CA2 or CB1 and CB2
type Control struct {
	in1, in2 bool // Input levels
	out2     bool // Output level of CA2/CB2
	pulse    bool // A pulse on CA2/CB2 is in progress

	// OnOutput is called when the output on CA2/CB2 changes
	OnOutput func(high bool)
}

type timer struct {
	counter uint16
	latch   uint16
	armed   bool // Will interrupt when it runs out. One-shot timers only do that once.
	skip    bool // Was just written to, so it doesn't count in this cycle
	reload  bool // Loads the latch instead of counting in the next cycle
}

// Init connects the VIA to the interrupt line
func (v *VIA) Init(irqLine *core.TriState) {
	v.irqLine = irqLine
	v.Reset()
}

// Reset does what the reset pin does. Registers are cleared, but not the timers or shift register.
func (v *VIA) Reset() {
	v.PortA.data, v.PortA.ddr = 0, 0
	v.PortB.data, v.PortB.ddr = 0, 0
	v.acr, v.pcr, v.ifr, v.ier = 0, 0, 0, 0
	v.t1.armed, v.t2.armed = false, false
	v.t1PB7 = true
	v.CA.in1, v.CA.in2, v.CB.in1, v.CB.in2 = true, true, true, true
	v.CA.pulse, v.CB.pulse = false, false
	v.updateIRQ()
	v.PortA.outputChanged()
	v.PortB.outputChanged()
	v.setCA2(true)
	v.setCB2(true)
}

func (v *VIA) ReadByte(addr uint16) uint8 {
	switch addr & 0x0f {
	case ORB:
		v.accessB(false)
		pins := v.PortB.input
		if v.acr&acrLatchB != 0 {
			pins = v.PortB.latch
		}
		value := v.PortB.data&v.PortB.ddr | pins&^v.PortB.ddr
		if v.acr&acrT1PB7 != 0 {
			value = value&0x7f | boolBit(v.t1PB7, 0x80)
		}
		return value
	case ORA:
		v.accessA()
		return v.readA()
	case ORANH:
		return v.readA()
	case DDRB:
		return v.PortB.ddr
	case DDRA:
		return v.PortA.ddr
	case T1CL:
		v.clearInterrupt(IntT1)
		return uint8(v.t1.counter)
	case T1CH:
		return uint8(v.t1.counter >> 8)
	case T1LL:
		return uint8(v.t1.latch)
	case T1LH:
		return uint8(v.t1.latch >> 8)
	case T2CL:
		v.clearInterrupt(IntT2)
		return uint8(v.t2.counter)
	case T2CH:
		return uint8(v.t2.counter >> 8)
	case SR:
		v.clearInterrupt(IntSR)
		return v.sr
	case ACR:
		return v.acr
	case PCR:
		return v.pcr
	case IFR:
		return v.ifr | boolBit(v.irqActive, intAny)
	default: // IER
		return v.ier | 0x80
	}
}

func (v *VIA) readA() uint8 {
	// Port A reads the pins, even the ones used as outputs
	if v.acr&acrLatchA != 0 {
		return v.PortA.latch
	}
	return v.PortA.pins()
}

func (v *VIA) WriteByte(addr uint16, data uint8) {
	switch addr & 0x0f {
	case ORB:
		v.PortB.data = data
		v.accessB(true)
		v.PortB.outputChanged()
	case ORA:
		v.PortA.data = data
		v.accessA()
		v.PortA.outputChanged()
	case ORANH:
		v.PortA.data = data
		v.PortA.outputChanged()
	case DDRB:
		v.PortB.ddr = data
		v.PortB.outputChanged()
	case DDRA:
		v.PortA.ddr = data
		v.PortA.outputChanged()
	case T1CL, T1LL:
		v.t1.latch = v.t1.latch&0xff00 | uint16(data)
	case T1CH:
		v.t1.latch = v.t1.latch&0x00ff | uint16(data)<<8
		v.t1.counter = v.t1.latch
		v.t1.armed, v.t1.skip, v.t1.reload = true, true, false
		v.t1PB7 = false
		v.clearInterrupt(IntT1)
	case T1LH:
		v.t1.latch = v.t1.latch&0x00ff | uint16(data)<<8
		v.clearInterrupt(IntT1)
	case T2CL:
		v.t2.latch = v.t2.latch&0xff00 | uint16(data)
	case T2CH:
		v.t2.counter = v.t2.latch&0x00ff | uint16(data)<<8
		v.t2.armed, v.t2.skip = true, true
		v.clearInterrupt(IntT2)
	case SR:
		v.sr = data
		v.clearInterrupt(IntSR)
	case ACR:
		v.acr = data
	case PCR:
		v.pcr = data
		v.setCA2(caMode(data) != modeLow)
		v.setCB2(cbMode(data) != modeLow)
	case IFR:
		v.ifr &^= data & 0x7f
		v.updateIRQ()
	case IER:
		if data&0x80 != 0 {
			v.ier |= data & 0x7f
		} else {
			v.ier &^= data & 0x7f
		}
		v.updateIRQ()
	}
}

func caMode(pcr uint8) int { return int(pcr>>1) & 7 }
func cbMode(pcr uint8) int { return int(pcr>>5) & 7 }

// accessA handles what happens when the CPU reads or writes port A with handshake
func (v *VIA) accessA() {
	mode := caMode(v.pcr)
	clear := uint8(IntCA1)
	if mode != modeIndependentNegative && mode != modeIndependentPositive {
		clear |= IntCA2
	}
	v.clearInterrupt(clear)
	switch mode {
	case modeHandshake:
		v.setCA2(false)
	case modePulse:
		v.setCA2(false)
		v.CA.pulse = true
	}
}

// accessB handles what happens when the CPU reads or writes port B. Only writes start a handshake.
func (v *VIA) accessB(write bool) {
	mode := cbMode(v.pcr)
	clear := uint8(IntCB1)
	if mode != modeIndependentNegative && mode != modeIndependentPositive {
		clear |= IntCB2
	}
	v.clearInterrupt(clear)
	if write {
		switch mode {
		case modeHandshake:
			v.setCB2(false)
		case modePulse:
			v.setCB2(false)
			v.CB.pulse = true
		}
	}
}

// Clock advances the VIA one cycle
func (v *VIA) Clock() {
	// Timer 1
	t1 := &v.t1
	switch {
	case t1.skip:
		t1.skip = false
	case t1.reload:
		t1.counter = t1.latch
		t1.reload = false
	default:
		t1.counter--
		if t1.counter == 0xffff {
			continuous := v.acr&acrT1Continous != 0
			if t1.armed {
				v.setInterrupt(IntT1)
				if continuous {
					v.t1PB7 = !v.t1PB7
				} else {
					v.t1PB7 = true
					t1.armed = false
				}
			}
			t1.reload = continuous
		}
	}
	// TODO: Timer 1 output on PB7 is visible when reading port B, but OnOutput doesn't see it

	// Timer 2. Counting pulses on PB6 isn't supported, so in that mode it just stands still.
	t2 := &v.t2
	if t2.skip {
		t2.skip = false
	} else if v.acr&acrT2Count == 0 {
		t2.counter--
		if t2.counter == 0xffff && t2.armed {
			v.setInterrupt(IntT2)
			t2.armed = false
		}
	}

	// Pulses on CA2 and CB2 last one cycle
	if v.CA.pulse {
		v.CA.pulse = false
		v.setCA2(true)
	}
	if v.CB.pulse {
		v.CB.pulse = false
		v.setCB2(true)
	}
}

// SetCA1 sets the level of the CA1 input
func (v *VIA) SetCA1(high bool) {
	if high == v.CA.in1 {
		return
	}
	v.CA.in1 = high
	if high == (v.pcr&0x01 != 0) {
		v.PortA.latch = v.PortA.pins()
		v.setInterrupt(IntCA1)
		if caMode(v.pcr) == modeHandshake {
			v.setCA2(true)
		}
	}
}

// SetCA2 sets the level of CA2 when it's used as an input
func (v *VIA) SetCA2(high bool) {
	if high == v.CA.in2 {
		return
	}
	v.CA.in2 = high
	if mode := caMode(v.pcr); mode < modeHandshake && high == (mode&modeInputPositive != 0) {
		v.setInterrupt(IntCA2)
	}
}

// SetCB1 sets the level of the CB1 input
func (v *VIA) SetCB1(high bool) {
	if high == v.CB.in1 {
		return
	}
	v.CB.in1 = high
	if high == (v.pcr&0x10 != 0) {
		v.PortB.latch = v.PortB.input
		v.setInterrupt(IntCB1)
		if cbMode(v.pcr) == modeHandshake {
			v.setCB2(true)
		}
	}
}

// SetCB2 sets the level of CB2 when it's used as an input
func (v *VIA) SetCB2(high bool) {
	if high == v.CB.in2 {
		return
	}
	v.CB.in2 = high
	if mode := cbMode(v.pcr); mode < modeHandshake && high == (mode&modeInputPositive != 0) {
		v.setInterrupt(IntCB2)
	}
}

// CA2 returns the output level of CA2. It's high when CA2 is an input.
func (v *VIA) CA2() bool {
	return v.CA.out2
}

// CB2 returns the output level of CB2. It's high when CB2 is an input.
func (v *VIA) CB2() bool {
	return v.CB.out2
}

func (v *VIA) setCA2(high bool) {
	if caMode(v.pcr) < modeHandshake {
		high = true
	}
	if high != v.CA.out2 {
		v.CA.out2 = high
		if v.CA.OnOutput != nil {
			v.CA.OnOutput(high)
		}
	}
}

func (v *VIA) setCB2(high bool) {
	if cbMode(v.pcr) < modeHandshake {
		high = true
	}
	if high != v.CB.out2 {
		v.CB.out2 = high
		if v.CB.OnOutput != nil {
			v.CB.OnOutput(high)
		}
	}
}

func (v *VIA) setInterrupt(bits uint8) {
	v.ifr |= bits
	v.updateIRQ()
}

func (v *VIA) clearInterrupt(bits uint8) {
	if v.ifr&bits != 0 {
		v.ifr &^= bits
		v.updateIRQ()
	}
}

func (v *VIA) updateIRQ() {
	active := v.ifr&v.ier&0x7f != 0
	if active == v.irqActive {
		return
	}
	v.irqActive = active
	if v.irqLine == nil {
		return
	}
	if active {
		v.irqLine.PullDown()
	} else {
		v.irqLine.Release()
	}
}

// Pins returns the state of the pins as seen from outside. Pins used as inputs are high.
func (p *Port) Pins() uint8 {
	return p.data&p.ddr | ^p.ddr
}

// pins returns the levels of the pins: outputs where there are outputs, otherwise what drives them
func (p *Port) pins() uint8 {
	return p.data&p.ddr | p.input&^p.ddr
}

// SetInputs sets the levels driven on the pins from outside
func (p *Port) SetInputs(data uint8) {
	p.input = data
}

func (p *Port) outputChanged() {
	if p.OnOutput != nil {
		p.OnOutput(p.Pins())
	}
}

func boolBit(b bool, bit uint8) uint8 {
	if b {
		return bit
	}
	return 0
}
