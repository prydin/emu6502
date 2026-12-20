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

package core

// Pins with a pull-up resistor: The three banking lines and the cassette sense switch
const portPullUps = 0x17

// ProcessorPort is the I/O port built into the 6510. It's visible at address 0 (direction) and 1 (data)
type ProcessorPort struct {
	direction uint8 // Corresponding bit is 0 for input, 1 for output
	data      uint8 // Output latch

	// PullDown returns the pins that something outside the CPU connects to ground. Optional.
	PullDown func() uint8

	// OnChange is called with the state of the output pins after a write. Pins used as inputs are
	// reported as high, since that's how the devices connected to them see it. Optional.
	OnChange func(pins uint8)
}

func (p *ProcessorPort) ReadByte(addr uint16) uint8 {
	if addr == 0 {
		return p.direction
	}
	input := uint8(portPullUps)
	if p.PullDown != nil {
		input &= ^p.PullDown()
	}
	return p.data&p.direction | input&^p.direction
}

func (p *ProcessorPort) WriteByte(addr uint16, data uint8) {
	if addr == 0 {
		p.direction = data
	} else {
		p.data = data
	}
	if p.OnChange != nil {
		p.OnChange(p.data | ^p.direction)
	}
}
