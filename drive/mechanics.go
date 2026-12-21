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

import "github.com/prydin/emu6502/disk"

const (
	firstHalfTrack = 2  // Track 1
	lastHalfTrack  = 84 // Track 42. The head can't go further.

	// Bits on port B of VIA 2
	pbStepper      = 0x03
	pbMotor        = 0x04
	pbLED          = 0x08
	pbWriteProtect = 0x10 // Input. 0 when the disk is write protected.
	pbDensity      = 0x60
	pbSync         = 0x80 // Input. 0 while a sync mark is passing under the head.

	byteReadyCycles = 2      // How long BYTE READY stays low
	diskChangeTime  = 300000 // How long the write protect sensor sees light when a disk is changed
)

// mechanics holds the state of the moving parts: the disk, the head and the motor. Writing isn't
// supported yet, so disks are always write protected.
type mechanics struct {
	drive  *Drive
	disk   *disk.D64
	tracks [][]byte // GCR data for each track, as on a real disk

	halfTrack int   // Position of the head. Half tracks are possible, but there's never any data there.
	phase     uint8 // Stepper motor phase
	motor     bool
	led       bool
	zone      int // Selects the bit rate

	track     []byte // Data under the head. Nil if none.
	bitPos    int    // Position of the head on the track
	ticks     int    // 16 MHz ticks since the last bit
	shift     uint16 // The last ten bits read
	bitCount  int    // Bits read since the last byte
	sync      bool
	byteReady int // Cycles until BYTE READY goes high again
	changing  int // Cycles until the disk is in place after a change

	// OnActivity is called when the motor or the LED is turned on or off. Optional.
	OnActivity func(motor, led bool)
}

func (m *mechanics) init(d *Drive) {
	m.drive = d
	m.halfTrack = 2 * disk.DirTrack
	d.Via2.PortB.OnOutput = m.output
	m.updateInputs()
}

// Insert puts a disk in the drive. Nil takes it out.
func (m *mechanics) Insert(d *disk.D64) {
	m.disk = d
	m.tracks = nil
	if d != nil {
		m.tracks = make([][]byte, d.Tracks()+1)
		for t := 1; t <= d.Tracks(); t++ {
			m.tracks[t] = d.EncodeTrack(t)
		}
	}
	// DOS notices that the disk has changed when the write protect sensor does
	m.changing = diskChangeTime
	m.updateTrack()
	m.updateInputs()
}

// Disk returns the disk in the drive, or nil if there's none
func (m *mechanics) Disk() *disk.D64 {
	return m.disk
}

// LED returns true if the activity light is on
func (m *mechanics) LED() bool {
	return m.led
}

// Motor returns true if the disk is spinning
func (m *mechanics) Motor() bool {
	return m.motor
}

// Track returns the position of the head. Halfway between two tracks gives a fraction.
func (m *mechanics) Track() float64 {
	return float64(m.halfTrack) / 2
}

// output is called when the drive changes the outputs on port B of VIA 2
func (m *mechanics) output(pins uint8) {
	phase := pins & pbStepper
	if phase == (m.phase+1)&pbStepper {
		m.step(1)
	} else if phase == (m.phase-1)&pbStepper {
		m.step(-1)
	}
	m.phase = phase
	m.zone = int(pins&pbDensity) >> 5
	motor, led := pins&pbMotor != 0, pins&pbLED != 0
	if motor != m.motor || led != m.led {
		m.motor, m.led = motor, led
		if m.OnActivity != nil {
			m.OnActivity(motor, led)
		}
	}
}

func (m *mechanics) step(direction int) {
	ht := m.halfTrack + direction
	if ht < firstHalfTrack || ht > lastHalfTrack {
		return
	}
	m.halfTrack = ht
	m.updateTrack()
}

// updateTrack finds the data under the head. Tracks have different lengths, so the position is scaled
// to stay at the same angle.
func (m *mechanics) updateTrack() {
	var track []byte
	if t := m.halfTrack / 2; m.halfTrack%2 == 0 && t < len(m.tracks) {
		track = m.tracks[t]
	}
	if len(track) > 0 && len(m.track) > 0 {
		m.bitPos = m.bitPos * len(track) / len(m.track)
	} else if len(track) > 0 {
		m.bitPos %= len(track) * 8
	}
	m.track = track
}

func (m *mechanics) updateInputs() {
	in := uint8(0)
	if !m.sync {
		in |= pbSync
	}
	if m.disk == nil || m.changing > 0 {
		in |= pbWriteProtect // Light reaches the sensor
	}
	m.drive.Via2.PortB.SetInputs(in)
}

func (m *mechanics) setSync(sync bool) {
	if sync != m.sync {
		m.sync = sync
		m.updateInputs()
	}
}

// clock advances the disk by one drive cycle
func (m *mechanics) clock() {
	if m.byteReady > 0 {
		m.byteReady--
		if m.byteReady == 0 {
			m.drive.Via2.SetCA1(true)
		}
	}
	if m.changing > 0 {
		m.changing--
		if m.changing == 0 {
			m.updateInputs()
		}
	}
	if !m.motor || m.track == nil {
		return
	}

	// A bit takes (16 - zone) * 4 ticks of a 16 MHz clock
	m.ticks += 16
	bitTime := (16 - m.zone) * 4
	if m.ticks < bitTime {
		return
	}
	m.ticks -= bitTime
	bit := m.track[m.bitPos>>3] >> (7 - m.bitPos&7) & 1
	m.bitPos++
	if m.bitPos == len(m.track)*8 {
		m.bitPos = 0
	}

	// Ten ones in a row is a sync mark. Bytes start after it. In write mode, CB2 is low and there's no
	// sync detection. Writing isn't supported, so the bits written are lost.
	m.shift = (m.shift<<1 | uint16(bit)) & 0x3ff
	if m.shift == 0x3ff && m.drive.Via2.CB2() {
		m.setSync(true)
		m.bitCount = 0
		return
	}
	m.setSync(false)
	m.bitCount++
	if m.bitCount == 8 {
		m.bitCount = 0
		m.byteComplete(uint8(m.shift))
	}
}

// byteComplete makes a byte available on port A and signals BYTE READY. It goes to CA1, and to the SO
// pin of the CPU if CA2 is high.
func (m *mechanics) byteComplete(data uint8) {
	v := &m.drive.Via2
	v.PortA.SetInputs(data)
	v.SetCA1(false)
	m.byteReady = byteReadyCycles
	if v.CA2() {
		m.drive.Cpu.SetOverflow()
	}
}
