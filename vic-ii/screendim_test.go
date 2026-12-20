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

package vic_ii

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestScreenDim(t *testing.T) {
	visible := (PalLastVisibleCycle - PalFirstVisibleCycle + 1) * 8
	require.Equal(t, visible, PalVisibleWidth, "Visible width doesn't match visible cycles")
	require.Equal(t, visible, PalLeftBorderWidth40Cols+PalContentWidth40Cols+PalRightBorderWidth40Cols, "Visible width doesn't add up")
	require.Equal(t, visible, PalLeftBorderWidth38Cols+PalContentWidth38Cols+PalRightBorderWidth38Cols, "Visible width doesn't add up")

	// vic-ii.txt: 3.9
	require.Equal(t, 51, PalContentTop25Lines)
	require.Equal(t, 251, PalContentBottom25Lines)
	require.Equal(t, 55, PalContentTop24Lines)
	require.Equal(t, 247, PalContentBottom24Lines)
}
