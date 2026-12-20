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
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prydin/emu6502/tape"
	"github.com/stretchr/testify/require"
)

// 10 PRINT"<text>"
func printProgram(text string) []byte {
	next := 0x0801 + 4 + 1 + len(text) + 2 + 1
	program := []byte{uint8(next), uint8(next >> 8), 10, 0, 0x99, '"'}
	program = append(program, text...)
	return append(program, '"', 0, 0, 0)
}

func (c *Commodore64) screenText() string {
	text := strings.Builder{}
	for i := uint16(0); i < 1000; i++ {
		ch := c.Bus.ReadByte(0x0400+i) & 0x7f
		if ch < 0x20 {
			ch += 0x40
		}
		text.WriteByte(ch)
	}
	return text.String()
}

// command clears the screen and types a command. Only ten characters fit in the keyboard buffer, so
// the command is printed on the screen first. Returns the screen when the command has finished.
func (c *Commodore64) command(t *testing.T, cmd string, maxFrames int) string {
	for i := uint16(0); i < 1000; i++ {
		c.Bus.WriteByte(0x0400+i, ' ')
	}
	for i := 0; i < len(cmd); i++ {
		c.Bus.WriteByte(0x0400+uint16(i), cmd[i]&0x3f)
	}
	// Home followed by return
	c.load(0x0277, 0x13, 0x0d)
	c.load(0x00c6, 2)
	for i := 0; i < maxFrames; i++ {
		runFrames(c, 1)
		if strings.Contains(c.screenText(), "READY.") {
			return c.screenText()
		}
	}
	t.Fatalf("\"%s\" didn't finish. Screen: %s", cmd, c.screenText())
	return ""
}

func (c *Commodore64) memory(addr uint16, size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = c.Bus.ReadByte(addr + uint16(i))
	}
	return data
}

func TestProcessorPort(t *testing.T) {
	c64, _ := bootC64(t)
	require.Equal(t, uint8(0x2f), c64.Bus.ReadByte(0))
	require.Equal(t, uint8(0x37), c64.Bus.ReadByte(1))
	c64.Tape.Insert(tape.New("", []int{100000000}))
	c64.Tape.Play()
	require.Equal(t, uint8(0x27), c64.Bus.ReadByte(1), "Sense should be low")
	c64.Tape.Stop()

	// Inputs are pulled high, so this selects the same banks as $37
	c64.Bus.WriteByte(1, 0x30)
	require.NotEqual(t, uint8(0x4c), c64.Bus.ReadByte(0xffd5))
	c64.Bus.WriteByte(0, 0x28)
	require.Equal(t, uint8(0x4c), c64.Bus.ReadByte(0xffd5))
}

func TestTape_Native(t *testing.T) {
	c64, _ := bootC64(t)
	program := printProgram("HELLO TAPE")
	c64.Tape.Insert(tape.FromPrograms("", tape.Program{Name: "HELLO", Start: 0x0801, Data: program}))

	// Leaders, header, delay after FOUND and program. Should take about half a minute
	screen := c64.command(t, "LOAD", 2500)
	require.Contains(t, screen, "SEARCHING")
	require.Contains(t, screen, "FOUND HELLO")
	require.Contains(t, screen, "LOADING")
	require.NotContains(t, screen, "ERROR")
	require.Equal(t, program, c64.memory(0x0801, len(program)))
	require.Contains(t, c64.command(t, "RUN", 100), "HELLO TAPE")

	// The motor must stop, or the next program would be missed
	position := c64.Tape.Position()
	runFrames(c64, 50)
	require.Equal(t, position, c64.Tape.Position())
}

func TestTape_Fast(t *testing.T) {
	c64, _ := bootC64(t)
	c64.Tape.Fast = true
	one, two := printProgram("NUMBER ONE"), printProgram("NUMBER TWO")
	code := []byte{0xa9, 0x05, 0x8d, 0x20, 0xd0, 0x60}
	c64.Tape.Insert(tape.FromPrograms("",
		tape.Program{Name: "ONE", Start: 0x0801, Data: one},
		tape.Program{Name: "TWO", Start: 0x0801, Data: two},
		tape.Program{Name: "CODE", Start: 0xc000, Data: code}))

	// Next program each time
	screen := c64.command(t, "LOAD", 20)
	require.Contains(t, screen, "FOUND ONE")
	require.NotContains(t, screen, "ERROR")
	require.Contains(t, c64.command(t, "RUN", 20), "NUMBER ONE")
	require.NotContains(t, c64.command(t, "LOAD", 20), "ERROR")
	require.Contains(t, c64.command(t, "RUN", 20), "NUMBER TWO")

	// By name, including one that requires rewinding
	require.NotContains(t, c64.command(t, "LOAD\"CODE\"", 20), "ERROR")
	require.Equal(t, code, c64.memory(0xc000, len(code)))
	c64.command(t, "NEW", 20) // BASIC is confused by programs loaded this high
	screen = c64.command(t, "LOAD\"TWO\"", 20)
	require.Contains(t, screen, "FOUND ONE")
	require.Contains(t, screen, "FOUND TWO")
	require.Equal(t, two, c64.memory(0x0801, len(two)))

	// Wraps around
	c64.command(t, "LOAD", 20)
	require.Contains(t, c64.command(t, "LOAD", 20), "FOUND ONE")

	screen = c64.command(t, "LOAD\"NOPE\"", 40)
	require.Contains(t, screen, "FILE NOT FOUND")
	require.Equal(t, 1, strings.Count(screen, "FOUND ONE"), "Should go through the tape only once")

	// Verify
	c64.command(t, "LOAD\"ONE\"", 20)
	c64.Tape.Rewind()
	screen = c64.command(t, "VERIFY", 20)
	require.Contains(t, screen, "VERIFYING")
	require.NotContains(t, screen, "ERROR")
	c64.Bus.WriteByte(0x0808, 'X')
	c64.Tape.Rewind()
	require.Contains(t, c64.command(t, "VERIFY", 20), "VERIFY  ERROR")
	require.Equal(t, uint8('X'), c64.Bus.ReadByte(0x0808))
	require.Equal(t, uint8(0x37), c64.Bus.ReadByte(1)|0x10, "Motor should be off")
}

func TestTape_FastDataFile(t *testing.T) {
	c64, _ := bootC64(t)
	c64.Tape.Fast = true
	// 10 OPEN1:INPUT#1,A$:PRINTA$:CLOSE1
	line := append([]byte{0x9f}, "1:\x841,A$:\x99A$:\xa01\x00"...)
	next := 0x0801 + 4 + len(line)
	program := append([]byte{uint8(next), uint8(next >> 8), 10, 0}, line...)
	program = append(program, 0, 0)

	header := make([]byte, tape.HeaderSize)
	header[0] = tape.HeaderDataFile
	tape.SetHeaderName(header, "DATA")
	block := make([]byte, tape.HeaderSize)
	block[0] = tape.HeaderData
	copy(block[1:], "FROM THE TAPE\r")
	pulses := tape.EncodeProgram(nil, tape.Program{Name: "READER", Start: 0x0801, Data: program})
	pulses = tape.EncodeBlock(pulses, header, 1000)
	pulses = tape.EncodeBlock(pulses, block, 1000)
	c64.Tape.Insert(tape.New("", pulses))
	c64.command(t, "LOAD", 20)
	screen := c64.command(t, "RUN", 40)
	require.Contains(t, screen, "FROM THE TAPE")
	require.NotContains(t, screen, "ERROR")
}

// Programs with their own loaders get the rest of the tape as pulses, even in fast mode
func TestTape_FastThenCustomLoader(t *testing.T) {
	c64, _ := bootC64(t)
	c64.Tape.Fast = true
	code := []byte{
		0x78,       // SEI
		0xa5, 0x01, // LDA $01
		0x29, 0x1f, // AND #$1F. Motor on
		0x85, 0x01, // STA $01
		0xa2, 0x00, // LDX #0
		0xad, 0x0d, 0xdc, // LOOP LDA $DC0D
		0x29, 0x10, // AND #$10
		0xf0, 0xf9, // BEQ LOOP
		0xad, 0x04, 0xdc, // LDA $DC04
		0x9d, 0x00, 0xc1, // STA $C100,X
		0xe8,       // INX
		0xd0, 0xf0, // BNE LOOP
		0xa9, 0x37, // LDA #$37. Motor off
		0x85, 0x01, // STA $01
		0x58, // CLI
		0x60, // RTS
	}
	pulses := tape.EncodeProgram(nil, tape.Program{Name: "TURBO", Start: 0xc000, Data: code})
	begin := len(pulses)
	for i := 0; i < 300; i++ {
		pulses = append(pulses, 208)
	}
	c64.Tape.Insert(tape.New("", pulses))
	require.NotContains(t, c64.command(t, "LOAD", 20), "ERROR")
	require.LessOrEqual(t, c64.Tape.Position(), begin)
	c64.command(t, "SYS49152", 100)
	// 78 pulses of trailer and a pause remain of the block
	require.InDelta(t, begin+256-79, c64.Tape.Position(), 3)
}

func TestTape_FastLongHeader(t *testing.T) {
	c64, _ := bootC64(t)
	c64.Tape.Fast = true
	program := printProgram("LONG HEADER")
	header := make([]byte, tape.HeaderSize+1)
	copy(header, []byte{tape.HeaderRelocatable, 0x01, 0x08, uint8(1 + len(program)), 0x08})
	tape.SetHeaderName(header, "LONG")
	header[tape.HeaderSize] = 0x55
	pulses := tape.EncodeBlock(nil, header, 1000)
	pulses = tape.EncodeBlock(pulses, program, 1000)
	c64.Tape.Insert(tape.New("", pulses))
	screen := c64.command(t, "LOAD", 20)
	require.Contains(t, screen, "FOUND LONG")
	require.NotContains(t, screen, "ERROR")
	require.NotEqual(t, uint8(0x55), c64.Bus.ReadByte(0x033c+tape.HeaderSize), "Must not write beyond the tape buffer")
	require.Contains(t, c64.command(t, "RUN", 20), "LONG HEADER")
}

func TestTape_Folder(t *testing.T) {
	dir, err := ioutil.TempDir("", "tape")
	require.NoError(t, err)
	defer os.RemoveAll(dir)
	program := printProgram("FROM DISK")
	write := func(name string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, ioutil.WriteFile(path, append([]byte{0x01, 0x08}, program...), 0600))
		return path
	}
	write("My Game.prg")
	write("secret.txt")
	sub := filepath.Join(dir, "tapes")
	require.NoError(t, os.Mkdir(sub, 0700))
	require.NoError(t, os.Rename(write("other.prg"), filepath.Join(sub, "other.prg")))

	c64, _ := bootC64(t)
	c64.Tape.Fast = true
	require.NoError(t, c64.Tape.InsertFile(dir))
	screen := c64.command(t, "LOAD\"MY GAME\"", 20)
	require.Contains(t, screen, "FOUND MY GAME")
	require.Equal(t, program, c64.memory(0x0801, len(program)))
	require.Contains(t, c64.command(t, "LOAD\"MY GAME.PRG\"", 40), "FOUND MY GAME")

	require.NoError(t, c64.Tape.InsertFile(filepath.Join(sub, "other.prg")))
	for _, name := range []string{"SECRET.TXT", "SECRET", "MY GAME", "../MY GAME"} {
		require.Contains(t, c64.command(t, "LOAD\""+name+"\"", 40), "FILE NOT FOUND", name)
	}
	require.Error(t, c64.Tape.InsertFile(filepath.Join(dir, "missing.tap")))
}
