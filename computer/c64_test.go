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
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCommodore64_Boot(t *testing.T) {
	c64, img := bootC64(t)
	savePNG("basic.png", img)
	text := ""
	for i := uint16(0); i < 1000; i++ {
		ch := c64.Bus.ReadByte(0x0400+i) & 0x7f
		if ch < 0x20 {
			ch += 0x40
		}
		text += string(rune(ch))
	}
	require.Contains(t, text, "COMMODORE 64 BASIC V2")
	require.Contains(t, text, "38911 BASIC BYTES FREE")
	require.Contains(t, text, "READY.")
}
