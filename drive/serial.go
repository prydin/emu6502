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

package drive

// SerialBus connects a computer to drives. It has three lines: ATN, CLK and DATA. They're open
// collector, so a line is low if anyone pulls it low and high otherwise.
type SerialBus struct {
	atn, clk, data bool // Pulled low by the computer
	next           struct{ atn, clk, data bool }
	drives         []*Drive

	// OnChange tells the computer the levels of CLK and DATA. True means high.
	OnChange func(clk, data bool)
}

// Connect plugs in a drive with a device number from 8 to 11
func (s *SerialBus) Connect(d *Drive, device uint8) {
	d.serial = s
	d.device = device
	s.drives = append(s.drives, d)
	s.update()
}

// SetHost sets which lines the computer pulls low. The lines change at the end of the clock cycle.
func (s *SerialBus) SetHost(atn, clk, data bool) {
	s.next.atn, s.next.clk, s.next.data = atn, clk, data
}

// Clock runs the drives for one cycle of the computer. It must be called after the computer's own CPU
// has done its work for the cycle. The outputs of the CIA don't change until the end of the cycle in which
// they're written, so the drives can't see a change until the cycle after. Fast loaders depend on it. They
// synchronize once per byte, and the drive starts sending the next bits too early if it reacts too soon.
func (s *SerialBus) Clock() {
	for _, d := range s.drives {
		d.Clock()
	}
	if n := s.next; n.atn != s.atn || n.clk != s.clk || n.data != s.data {
		s.atn, s.clk, s.data = n.atn, n.clk, n.data
		s.update()
	}
}

// Update tells everyone the levels of the lines
func (s *SerialBus) Update() {
	s.update()
}

func (s *SerialBus) update() {
	atnLow, clkLow, dataLow := s.atn, s.clk, s.data
	for _, d := range s.drives {
		clkLow = clkLow || d.clkOut
		// The drive pulls DATA low by itself when ATN doesn't match the ATN acknowledge output. That
		// way, the computer knows that a drive is listening even before the drive's CPU has reacted.
		dataLow = dataLow || d.dataOut || d.atnAck != atnLow
	}
	for _, d := range s.drives {
		d.setBusInputs(atnLow, clkLow, dataLow)
	}
	if s.OnChange != nil {
		s.OnChange(!clkLow, !dataLow)
	}
}
