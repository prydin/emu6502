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

package keyboard

import (
	p "github.com/faiface/pixel/pixelgl"
	"github.com/prydin/emu6502/cia"
)

// Keys that are in the same place on the C64 and act the same way with shift. The rest are in the list of
// symbols below. Zero means that there's no such key.
var keyMatrix = [8][8]p.Button{
	{p.KeyEscape, p.KeyQ, p.KeyLeftSuper, p.KeySpace, 0, p.KeyLeftControl, p.KeyTab, p.Key1},
	{p.KeySlash, 0, 0, p.KeyRightShift, p.KeyHome, 0, 0, p.KeyBackslash},
	{p.KeyComma, 0, 0, p.KeyPeriod, 0, p.KeyL, p.KeyP, 0},
	{p.KeyN, p.KeyO, p.KeyK, p.KeyM, 0, p.KeyJ, p.KeyI, 0},
	{p.KeyV, p.KeyU, p.KeyH, p.KeyB, 0, p.KeyG, p.KeyY, 0},
	{p.KeyX, p.KeyT, p.KeyF, p.KeyC, 0, p.KeyD, p.KeyR, p.Key5},
	{p.KeyLeftShift, p.KeyE, p.KeyS, p.KeyZ, p.Key4, p.KeyA, p.KeyW, p.Key3},
	{p.KeyDown, p.KeyF5, p.KeyF3, p.KeyF1, p.KeyF7, p.KeyRight, p.KeyEnter, p.KeyBackspace},
}

// symbol is a character that's typed differently on a US keyboard and on a C64. On the C64, for example,
// the asterisk has a key of its own and is typed without shift.
type symbol struct {
	key      p.Button
	shift    bool // Shift is needed on the PC keyboard
	row, col int  // The key on the C64
	c64Shift bool // Shift is needed on the C64
}

var symbols = []symbol{
	{p.Key2, false, 0, 4, false},
	{p.Key2, true, 2, 1, false}, // @
	{p.Key6, false, 5, 4, false},
	{p.Key6, true, 1, 1, false}, // Up arrow
	{p.Key7, false, 4, 7, false},
	{p.Key7, true, 5, 4, true}, // &
	{p.Key8, false, 4, 4, false},
	{p.Key8, true, 1, 6, false}, // *
	{p.Key9, false, 3, 7, false},
	{p.Key9, true, 4, 4, true}, // (
	{p.Key0, false, 3, 4, false},
	{p.Key0, true, 3, 7, true}, // )
	{p.KeyMinus, false, 2, 4, false},
	{p.KeyMinus, true, 0, 6, false}, // Left arrow. It has the same code as underscore.
	{p.KeyEqual, false, 1, 2, false},
	{p.KeyEqual, true, 2, 7, false}, // +
	{p.KeySemicolon, false, 1, 5, false},
	{p.KeySemicolon, true, 2, 2, false},  // :
	{p.KeyApostrophe, false, 4, 7, true}, // '
	{p.KeyApostrophe, true, 0, 4, true},  // "
	{p.KeyLeftBracket, false, 2, 2, true},
	{p.KeyRightBracket, false, 1, 5, true},
}

// symbolsByRow has the same symbols sorted by their row on the C64
var symbolsByRow = func() (rows [8][]symbol) {
	for _, s := range symbols {
		rows[s.row] = append(rows[s.row], s)
	}
	return
}()

type KeyProvider interface {
	Pressed(b p.Button) bool
}

type Keyboard struct {
	cia      *cia.CIA
	provider KeyProvider

	// Whether shift was down when a symbol key was pressed. We stick to that until the key is released.
	// Otherwise, letting go of shift slightly before the key would type another character.
	symbolState [p.KeyLast + 1]symbolState
}

type symbolState uint8

const (
	released symbolState = iota
	pressed
	pressedWithShift
)

func (k *Keyboard) Init(cia *cia.CIA) {
	k.cia = cia
}

func (k *Keyboard) SetProvider(provider KeyProvider) {
	k.provider = provider
}

func (k *Keyboard) Clock() {
	k.cia.PortB.SetInputs(k.scan())
}

func (k *Keyboard) scan() uint8 {
	mask := k.cia.PortA.ReadOutputs()
	if mask == 0xff {
		return 0xff
	}

	// Count cleared bits and find position of the last one
	m := ^mask
	n := 0
	p := 0
	i := 0
	for m != 0 {
		if m&0x01 != 0 {
			p = i
			n++
		}
		m >>= 1
		i++
	}

	// Fast path: Only one bit cleared
	if n == 1 {
		return k.scanRow(7 - p)
	}
	// Slow path: Scan entire matrix
	result := uint8(0xff)
	for row := 0; row < 8; row++ {
		if mask&0x80 == 0 {
			cr := k.scanRow(row)
			result &= cr
		}
		mask <<= 1
	}
	return result
}

func (k *Keyboard) scanRow(row int) uint8 {
	result := uint8(0xff)
	for col, key := range keyMatrix[row] {
		down := false
		if key == p.KeyLeftShift || key == p.KeyRightShift {
			down = k.shiftDown(key)
		} else if key != 0 {
			down = k.provider.Pressed(key)
		}
		if down {
			result &^= 0x80 >> uint(col)
		}
	}
	for _, s := range symbolsByRow[row] {
		if k.symbolDown(s) {
			result &^= 0x80 >> uint(s.col)
		}
	}
	return result
}

// symbolDown returns true if the keys needed to type a symbol are pressed
func (k *Keyboard) symbolDown(s symbol) bool {
	state := &k.symbolState[s.key]
	if !k.provider.Pressed(s.key) {
		*state = released
		return false
	}
	if *state == released {
		*state = pressed
		if k.provider.Pressed(p.KeyLeftShift) || k.provider.Pressed(p.KeyRightShift) {
			*state = pressedWithShift
		}
	}
	return s.shift == (*state == pressedWithShift)
}

// shiftDown returns true if a shift key should look pressed to the C64. While a symbol is being typed, that
// depends on what the C64 needs and not on the actual key.
func (k *Keyboard) shiftDown(key p.Button) bool {
	for _, s := range symbols {
		if k.symbolDown(s) {
			return s.c64Shift && key == p.KeyLeftShift
		}
	}
	return k.provider.Pressed(key)
}
