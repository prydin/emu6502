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

// Drive is the tape drive. Like the real one, it only moves the tape if a button is pressed and the
// computer has turned on the motor.
type Drive struct {
	tape      *Tape
	position  int // Index of the next pulse
	remaining int // Cycles until then
	play      bool
	motor     bool

	// OnPulse is called for each pulse read from the tape
	OnPulse func()
}

// Insert replaces the tape in the drive. All buttons are released. Use nil to just remove the tape.
func (d *Drive) Insert(t *Tape) {
	d.tape = t
	d.play = false
	d.Seek(0)
}

// Tape returns the tape in the drive or nil if it's empty
func (d *Drive) Tape() *Tape {
	return d.tape
}

// Play presses the play button
func (d *Drive) Play() {
	d.play = d.tape != nil
}

// Stop releases the play button
func (d *Drive) Stop() {
	d.play = false
}

// IsPlaying returns true if the play button is pressed, even if the motor is off
func (d *Drive) IsPlaying() bool {
	return d.play
}

// SetMotor is controlled by the computer
func (d *Drive) SetMotor(on bool) {
	d.motor = on
}

// Position returns the index of the next pulse
func (d *Drive) Position() int {
	return d.position
}

// Seek winds the tape to a specific pulse
func (d *Drive) Seek(position int) {
	d.position = position
	d.remaining = 0
	if d.tape != nil && position < len(d.tape.Pulses) {
		d.remaining = d.tape.Pulses[position]
	}
}

// Clock must be called once per clock cycle
func (d *Drive) Clock() {
	if !d.motor || !d.play || d.remaining == 0 {
		return
	}
	d.remaining--
	if d.remaining == 0 {
		d.Seek(d.position + 1)
		if d.OnPulse != nil {
			d.OnPulse()
		}
	}
}

// NextBlock returns the first block that hasn't been passed yet, or nil if there isn't any
func (d *Drive) NextBlock() *Block {
	return d.find(func(*Block) bool { return true })
}

// NextHeader returns the header of the next file, or nil if there isn't any
func (d *Drive) NextHeader() *Block {
	return d.find((*Block).IsHeader)
}

func (d *Drive) find(wanted func(*Block) bool) *Block {
	if d.tape != nil {
		for i := range d.tape.Blocks {
			b := &d.tape.Blocks[i]
			if b.Sync >= d.position && wanted(b) {
				return b
			}
		}
	}
	return nil
}
