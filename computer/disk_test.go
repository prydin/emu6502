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
	"os"
	"testing"

	"github.com/prydin/emu6502/disk"
	"github.com/stretchr/testify/require"
)

func bootWithDrive(t *testing.T, d *disk.D64) *Commodore64 {
	c64, _ := bootC64(t)
	wd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir("..")) // ROMs are found relative to the root of the project
	defer os.Chdir(wd)
	require.NoError(t, c64.AttachDrive())
	if d != nil {
		c64.Drive.Insert(d)
	}
	runFrames(c64, 100) // Let the drive start
	return c64
}

// enter types a line without waiting for READY, which a program line doesn't print
func (c *Commodore64) enter(line string) {
	for i := uint16(0); i < 1000; i++ {
		c.Bus.WriteByte(0x0400+i, ' ')
	}
	for i := 0; i < len(line); i++ {
		c.Bus.WriteByte(0x0400+uint16(i), line[i]&0x3f)
	}
	c.load(0x0277, 0x13, 0x0d) // Home and return
	c.load(0x00c6, 2)
	runFrames(c, 5)
}

// status reads the error channel of the drive. INPUT# only works in a program.
func (c *Commodore64) status(t *testing.T) string {
	c.enter(`10 OPEN1,8,15:INPUT#1,A,B$:PRINTA;B$:CLOSE1`)
	screen := c.command(t, "RUN", 500)
	c.command(t, "NEW", 5)
	return screen
}

func testDisk(t *testing.T) *disk.D64 {
	d := disk.Format("test disk", "ab")
	require.NoError(t, d.AddFile("hello", append([]byte{0x01, 0x08}, printProgram("HELLO FROM DISK")...)))
	return d
}

func TestDisk_NoDrive(t *testing.T) {
	c64, _ := bootC64(t)
	require.Contains(t, c64.command(t, `LOAD"X",8`, 200), "?DEVICE NOT PRESENT")
}

func TestDisk_Status(t *testing.T) {
	c64 := bootWithDrive(t, nil)
	require.Contains(t, c64.status(t), " 73 CBM DOS V2.6 1541")
}

func TestDisk_Directory(t *testing.T) {
	c64 := bootWithDrive(t, testDisk(t))
	screen := c64.command(t, `LOAD"$",8`, 1000)
	require.Contains(t, screen, "SEARCHING FOR $")
	require.NotContains(t, screen, "ERROR")
	screen = c64.command(t, "LIST", 100)
	require.Contains(t, screen, `"TEST DISK       " AB 2A`, screen)
	require.Contains(t, screen, `1    "HELLO"            PRG`, screen)
	require.Contains(t, screen, "663 BLOCKS FREE.", screen)
}

func TestDisk_LoadAndRun(t *testing.T) {
	c64 := bootWithDrive(t, testDisk(t))
	screen := c64.command(t, `LOAD"HELLO",8`, 1000)
	require.Contains(t, screen, "LOADING")
	require.NotContains(t, screen, "ERROR")
	require.Contains(t, c64.command(t, "RUN", 20), "HELLO FROM DISK")
}

func TestDisk_LoadAbsolute(t *testing.T) {
	data := make([]byte, 3000)
	for i := range data {
		data[i] = uint8(i*13 + i>>8)
	}
	d := disk.Format("absolute", "xy")
	require.NoError(t, d.AddFile("first", []byte{0x01, 0x08, 0, 0, 0}))
	require.NoError(t, d.AddFile("data", append([]byte{0x00, 0xc0}, data...)))
	c64 := bootWithDrive(t, d)
	screen := c64.command(t, `LOAD"D*",8,1`, 3000)
	require.NotContains(t, screen, "ERROR", screen)
	require.Equal(t, data, c64.memory(0xc000, len(data)))
	end := uint16(0xc000 + len(data))
	require.Equal(t, []byte{uint8(end), uint8(end >> 8)}, c64.memory(0xae, 2), "End address")
}

func TestDisk_FileNotFound(t *testing.T) {
	c64 := bootWithDrive(t, testDisk(t))
	screen := c64.command(t, `LOAD"NOTHING",8`, 1000)
	require.Contains(t, screen, "?FILE NOT FOUND", screen)
	require.Contains(t, c64.status(t), " 62 FILE NOT FOUND")
}

// TestDisk_FastLoaderTiming runs a transfer of the kind fast loaders use. The two computers synchronize once
// per byte. After that, the drive sends two bits every eight cycles and the C64 has to read them in between.
func TestDisk_FastLoaderTiming(t *testing.T) {
	c64 := bootWithDrive(t, testDisk(t))
	c64.Bus.WriteByte(0xd011, 0x0b) // Bad lines would ruin the timing
	runFrames(c64, 2)

	driveCode := []uint8{
		0x78,       // 0300 SEI
		0xa2, 0x00, // 0301 LDX #$00     The byte to send
		0xa0, 0x08, // 0303 LDY #$08     CLK low: Busy
		0x8c, 0x00, 0x18, // STY $1800
		0x8a, 0x29, 0x03, 0xa8, 0xb9, 0x60, 0x03, 0x85, 0x40, // Look up port values for each pair of bits
		0x8a, 0x4a, 0x4a, 0x29, 0x03, 0xa8, 0xb9, 0x60, 0x03, 0x85, 0x41,
		0x8a, 0x4a, 0x4a, 0x4a, 0x4a, 0x29, 0x03, 0xa8, 0xb9, 0x60, 0x03, 0x85, 0x42,
		0x8a, 0x4a, 0x4a, 0x4a, 0x4a, 0x4a, 0x4a, 0x29, 0x03, 0xa8, 0xb9, 0x60, 0x03, 0x85, 0x43,
		0xa5, 0x40, // 0338 LDA $40
		0xa0, 0x00, // LDY #$00           CLK high: Ready
		0x8c, 0x00, 0x18, // STY $1800
		0xac, 0x00, 0x18, // 033F LDY $1800     Wait for the C64 to release DATA
		0xd0, 0xfb, // BNE $033F
		0x8d, 0x00, 0x18, // STA $1800
		0xad, 0x41, 0x00, 0x8d, 0x00, 0x18, // LDA $0041, STA $1800
		0xad, 0x42, 0x00, 0x8d, 0x00, 0x18,
		0xad, 0x43, 0x00, 0x8d, 0x00, 0x18,
		0xe8,       // 0359 INX
		0xd0, 0xa7, // BNE $0303
		0x4c, 0x03, 0x03, // JMP $0303
		0xea,
		0x00, 0x02, 0x08, 0x0a, // 0360 Bit 0 goes to DATA and bit 1 to CLK
	}
	c64Code := []uint8{
		0x78,       // C000 SEI
		0xa0, 0x00, // LDY #$00
		0xa9, 0x23, 0x8d, 0x00, 0xdd, // LDA #$23, STA $DD00   DATA low: Not ready
		0xa2, 0x00, 0xca, 0xd0, 0xfd, // Give the drive time to start
		0x2c, 0x00, 0xdd, 0x50, 0xfb, // C00D BIT $DD00, BVC   Wait for the drive to be ready
		0xa9, 0x03, 0x8d, 0x00, 0xdd, // LDA #$03, STA $DD00   Release DATA
		0xea, 0xea, 0xea, 0xea, 0xea,
		0xad, 0x00, 0xdd, 0x8d, 0xfb, 0x00, // LDA $DD00, STA $00FB
		0xad, 0x00, 0xdd, 0x8d, 0xfc, 0x00,
		0xad, 0x00, 0xdd, 0x8d, 0xfd, 0x00,
		0xad, 0x00, 0xdd, 0x8d, 0xfe, 0x00,
		0xa9, 0x23, 0x8d, 0x00, 0xdd, // DATA low
		0x2c, 0x00, 0xdd, 0x70, 0xfb, // Wait for the drive to be busy
		0xa5, 0xfb, 0x99, 0x00, 0xc2, // Store what we read
		0xa5, 0xfc, 0x99, 0x00, 0xc3,
		0xa5, 0xfd, 0x99, 0x00, 0xc4,
		0xa5, 0xfe, 0x99, 0x00, 0xc5,
		0xc8,       // INY
		0xd0, 0xb8, // BNE $C00D
		0x4c, 0x55, 0xc0, // C055 JMP $C055
	}
	c64.load(0xc000, c64Code...)
	for i, b := range driveCode {
		c64.Drive.Bus.WriteByte(0x0300+uint16(i), b)
	}
	c64.Cpu.SetPC(0xc000)
	c64.Drive.Cpu.SetPC(0x0300)
	runFrames(c64, 10)
	require.InDelta(t, 0xc056, c64.Cpu.PC(), 2, "transfer should have finished")

	var sent, received []uint8
	for i := 0; i < 256; i++ {
		value := uint8(0)
		for pair := uint(0); pair < 4; pair++ {
			lines := ^c64.Bus.ReadByte(0xc200 + uint16(pair)<<8 + uint16(i))
			value |= (lines>>7 | lines>>5&0x02) << (2 * pair)
		}
		sent = append(sent, uint8(i))
		received = append(received, value)
	}
	require.Equal(t, sent, received)
}
