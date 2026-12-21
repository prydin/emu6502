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
	"strings"
	"testing"

	"github.com/faiface/pixel/pixelgl"
	"github.com/stretchr/testify/require"
)

// fakeKeys is a keyboard where the test decides what's pressed
type fakeKeys map[pixelgl.Button]bool

func (f fakeKeys) Pressed(b pixelgl.Button) bool { return f[b] }

// TestKeyboard_Symbols types on a US keyboard and checks what ends up on the screen
func TestKeyboard_Symbols(t *testing.T) {
	const shift = pixelgl.KeyLeftShift
	c64, _ := bootC64(t)
	keys := fakeKeys{}
	c64.Keyboard.SetProvider(keys)
	c64.command(t, "NEW", 5) // Clears the screen

	typeKeys := func(shifted bool, row ...pixelgl.Button) {
		for _, key := range row {
			keys[shift] = shifted
			runFrames(c64, 2)
			keys[key] = true
			runFrames(c64, 3)
			keys[shift] = false // Letting go of shift first is easily done and shouldn't matter
			runFrames(c64, 3)
			delete(keys, key)
			runFrames(c64, 3)
		}
	}
	digits := []pixelgl.Button{pixelgl.Key1, pixelgl.Key2, pixelgl.Key3, pixelgl.Key4, pixelgl.Key5,
		pixelgl.Key6, pixelgl.Key7, pixelgl.Key8, pixelgl.Key9, pixelgl.Key0}
	symbols := []pixelgl.Button{pixelgl.KeyMinus, pixelgl.KeyEqual, pixelgl.KeySemicolon, pixelgl.KeyComma,
		pixelgl.KeyPeriod, pixelgl.KeySlash, pixelgl.KeyA}
	typeKeys(false, digits...)
	typeKeys(true, digits...)
	typeKeys(false, symbols...)
	typeKeys(true, symbols[1:6]...)
	typeKeys(false, pixelgl.KeyLeftBracket, pixelgl.KeyRightBracket, pixelgl.KeyApostrophe)
	typeKeys(true, pixelgl.KeyApostrophe)

	require.Contains(t, strings.TrimSpace(c64.screenText()), `1234567890!@#$%^&*()-=;,./A+:<>?[]'"`)
}
