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

package cia

import (
	"github.com/prydin/emu6502/core"
	"sync/atomic"
)

const (
	PRA     = 0x00 // Port A
	PRB     = 0x01 // Port Bus
	DDRA    = 0x02 // Data direction A
	DDRB    = 0x03 // Data direction Bus
	TALO    = 0x04 // Timer A Low
	TAHI    = 0x05 // Timer A High
	TBLO    = 0x06 // Timer Bus Low
	TBHI    = 0x07 // Timer Bus High
	TOD10TH = 0x08 // Time of day 10th seconds
	TODSEC  = 0x09 // Time of day seconds
	TODMIN  = 0x0a // Time of day minutes
	TODHR   = 0x0b // Time of day hours
	SDR     = 0x0c // Serial shift register
	ICR     = 0x0d // Interrupt control
	CRA     = 0x0e // Timer A control
	CRB     = 0x0f // Timer Bus control
)

// Bits in the timer control registers
const (
	crStart     = 0x01
	crOneShot   = 0x08
	crForceLoad = 0x10
	crASource   = 0x20 // Timer A: Count CNT pulses instead of clock cycles
	crBSource   = 0x60 // Timer B: Two bits selecting the source

	crBSourceClock      = 0x00
	crBSourceTimerA     = 0x40
	crBSourceTimerAGate = 0x60 // Timer A while CNT is high. We don't emulate the pin, so it's always high
)

// Interrupt control register
const (
	icrTimerA = 0x01
	icrTimerB = 0x02
	icrFlag   = 0x10 // Negative edge on the FLAG pin
	icrSet    = 0x80 // Write: Set or clear mask bits
	icrActive = 0x80 // Read: Interrupt line is active
)

type CIA struct {
	PortA  Port
	PortB  Port
	TimerA Timer
	TimerB Timer

	intLine    *core.TriState // The CPU pin we're connected to
	icr        uint8          // Interrupts that have occurred
	icrMask    uint8          // Interrupts that are enabled
	intPending bool           // The line will be pulled down in the next cycle
	intActive  bool           // The line is being pulled down
}

type Port struct {
	data    uint8 // Output latch
	input   uint8 // State of pins used as inputs
	ddr     uint8 // Corresponding it is 0 for input, 1 for output
	PullUps uint8 // Corresponding bit set 1 simulates pullup-resistor

	// OnOutput is called with the state of the pins when the CPU writes to the port. Optional.
	OnOutput func(pins uint8)
}

// Stages in the timer pipeline. Writing to a control register doesn't have any immediate effect.
// Instead, signals travel through a few stages, one per clock cycle, before they do their job.
const (
	count0 = 1 << iota
	count1
	count2
	count3 // The counter is decremented
	load0
	load1 // The counter is loaded from the latch

	pipelineShift = count1 | count2 | count3 | load1 // Stages receiving the signal from the one before
)

type Timer struct {
	pendingTicks int64 // Pulses on CNT that haven't been counted yet
	counter      uint16
	latch        uint16
	control      uint8
	countSource  uint8 // The bits in the control register selecting what to count
	pipeline     uint8
}

// Init connects the CIA to the IRQ pin of the CPU
func (c *CIA) Init(bus *core.Bus) {
	c.init(&bus.NotIRQ)
}

// InitNMI connects the CIA to the NMI pin of the CPU instead of the IRQ pin
func (c *CIA) InitNMI(bus *core.Bus) {
	c.init(&bus.NotNMI)
}

func (c *CIA) init(line *core.TriState) {
	c.intLine = line
	c.TimerA = Timer{latch: 0xffff, counter: 0xffff, countSource: crASource}
	c.TimerB = Timer{latch: 0xffff, counter: 0xffff, countSource: crBSource}
}

func (c *CIA) WriteByte(addr uint16, data uint8) {
	addr &= 0x0f
	switch addr {
	case PRA:
		c.PortA.internalWrite(data)
	case PRB:
		c.PortB.internalWrite(data)
	case DDRA:
		c.PortA.setDirection(data)
	case DDRB:
		c.PortB.setDirection(data)
	case TALO:
		c.TimerA.setLatchLow(data)
	case TAHI:
		c.TimerA.setLatchHigh(data)
	case TBLO:
		c.TimerB.setLatchLow(data)
	case TBHI:
		c.TimerB.setLatchHigh(data)
	case ICR:
		if data&icrSet != 0 {
			c.icrMask |= data & 0x1f
		} else {
			c.icrMask &= ^data
		}
		c.checkInterrupt()
	case CRA:
		c.TimerA.setControl(data)
	case CRB:
		c.TimerB.setControl(data)
	}
	// TODO: Time of day clock and serial port
}

func (c *CIA) ReadByte(addr uint16) uint8 {
	addr &= 0x0f
	switch addr {
	case PRA:
		return c.PortA.internalRead()
	case PRB:
		return c.PortB.internalRead()
	case DDRA:
		return c.PortA.ddr
	case DDRB:
		return c.PortB.ddr
	case TALO:
		return uint8(c.TimerA.counter & 0xff)
	case TAHI:
		return uint8(c.TimerA.counter >> 8)
	case TBLO:
		return uint8(c.TimerB.counter & 0xff)
	case TBHI:
		return uint8(c.TimerB.counter >> 8)
	case ICR:
		// Reading clears everything and releases the interrupt line
		icr := c.icr
		c.icr = 0
		c.intPending = false
		if c.intActive {
			icr |= icrActive
			c.intActive = false
			c.intLine.Release()
		}
		return icr
	case CRA:
		return c.TimerA.control
	case CRB:
		return c.TimerB.control
	}
	return 0xff // TODO: Time of day clock and serial port
}

func (c *CIA) Clock() {
	// An interrupt reaches the CPU one cycle after the timer ran out
	if c.intPending {
		c.intPending = false
		c.intActive = true
		c.intLine.PullDown()
	}

	// Preserve the order A -> B since A can tick B if it reaches zero
	underflowA := c.TimerA.Clock()
	if underflowA {
		c.icr |= icrTimerA
		source := c.TimerB.control & crBSource
		if c.TimerB.control&crStart != 0 && (source == crBSourceTimerA || source == crBSourceTimerAGate) {
			c.TimerB.pipeline |= count1
		}
	}
	underflowB := c.TimerB.Clock()
	if underflowB {
		c.icr |= icrTimerB
	}
	if underflowA || underflowB {
		c.checkInterrupt()
	}
}

// PulseFlag signals a negative edge on the FLAG pin
func (c *CIA) PulseFlag() {
	c.icr |= icrFlag
	c.checkInterrupt()
}

func (c *CIA) checkInterrupt() {
	if c.icr&c.icrMask != 0 && !c.intActive {
		c.intPending = true
	}
}

// ReadOutputs returns the state of the pins as seen from the outside
func (p *Port) ReadOutputs() uint8 {
	return p.data&p.ddr | p.PullUps & ^p.ddr
}

func (p *Port) internalRead() uint8 {
	return p.data&p.ddr | p.input & ^p.ddr
}

func (p *Port) internalWrite(data uint8) {
	// The latch is written even for pins used as inputs. It becomes visible if the direction changes.
	p.data = data
	p.outputChanged()
}

func (p *Port) setDirection(ddr uint8) {
	p.ddr = ddr
	p.outputChanged()
}

func (p *Port) outputChanged() {
	if p.OnOutput != nil {
		p.OnOutput(p.ReadOutputs())
	}
}

func (p *Port) SetInputs(data uint8) {
	p.input = data
}

func (t *Timer) PulseCNT() {
	// TODO: Implement pin state instead
	atomic.AddInt64(&t.pendingTicks, 1)
}

func (t *Timer) setLatchLow(data uint8) {
	t.latch = t.latch&0xff00 | uint16(data)
}

func (t *Timer) setLatchHigh(data uint8) {
	t.latch = t.latch&0x00ff | uint16(data)<<8
	if t.control&crStart == 0 {
		t.pipeline |= load0
	}
}

func (t *Timer) setControl(data uint8) {
	t.control = data & ^uint8(crForceLoad)
	if t.countsClock() {
		t.pipeline |= count0 | count1
	} else {
		t.pipeline &= ^uint8(count0 | count1)
	}
	if data&crForceLoad != 0 {
		t.pipeline |= load0
	}
	// TODO: Handle output modes
}

// countsClock returns true if the timer is running and counts clock cycles
func (t *Timer) countsClock() bool {
	return t.control&crStart != 0 && t.control&t.countSource == 0
}

// Clock advances the timer by one cycle. Returns true if it ran out.
func (t *Timer) Clock() bool {
	if atomic.LoadInt64(&t.pendingTicks) > 0 {
		atomic.AddInt64(&t.pendingTicks, -1)
		if t.control&crStart != 0 && t.control&t.countSource == 0x20 {
			t.pipeline |= count1
		}
	}

	if t.pipeline&count3 != 0 {
		t.counter--
	}
	underflow := t.counter == 0 && t.pipeline&count2 != 0
	if underflow {
		if t.control&crOneShot != 0 {
			t.control &= ^uint8(crStart)
			t.pipeline &= ^uint8(count0 | count1 | count2)
		}
		t.pipeline |= load1
	}
	if t.pipeline&load1 != 0 {
		// Loading the counter takes the place of a count
		t.counter = t.latch
		t.pipeline &= ^uint8(count2)
	}

	t.pipeline = t.pipeline << 1 & pipelineShift
	if t.countsClock() {
		t.pipeline |= count0
	}
	return underflow
}
