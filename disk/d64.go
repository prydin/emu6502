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

// Package disk reads and writes D64 disk images and converts them to the bit patterns on a real disk
package disk

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	SectorSize = 256
	DirTrack   = 18 // The track holding the BAM and the directory

	Tracks         = 35 // Standard number of tracks
	ExtendedTracks = 40 // Some images have five extra tracks

	blockData   = 254 // Payload in a file block. The first two bytes link to the next block
	dirEntry    = 32
	nameLength  = 16
	padding     = 0xa0 // Fills up names
	fileTypePRG = 0x82 // PRG, properly closed
)

// File types in the directory
const (
	TypeDEL = iota
	TypeSEQ
	TypePRG
	TypeUSR
	TypeREL
)

// D64 is a disk image. It holds all sectors in order, track by track, followed by an optional
// error code for each sector.
type D64 struct {
	Name   string // Usually the name of the image file
	tracks int
	data   []byte
	errors []byte
}

// File is an entry in the directory
type File struct {
	Name   []byte // PETSCII, without padding
	Type   int
	Track  int // First block
	Sector int
	Blocks int
}

// SectorsPerTrack returns the number of sectors on a track. The outer tracks are longer and fit more.
func SectorsPerTrack(track int) int {
	switch {
	case track <= 17:
		return 21
	case track <= 24:
		return 19
	case track <= 30:
		return 18
	default:
		return 17
	}
}

func sectorsBefore(track int) int {
	n := 0
	for t := 1; t < track; t++ {
		n += SectorsPerTrack(t)
	}
	return n
}

// Load reads an image from a file
func Load(path string) (*D64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(filepath.Base(path), data)
}

// Parse makes an image from the contents of a D64 file
func Parse(name string, data []byte) (*D64, error) {
	for _, tracks := range []int{Tracks, ExtendedTracks} {
		sectors := sectorsBefore(tracks + 1)
		switch len(data) {
		case sectors * SectorSize:
			return &D64{Name: name, tracks: tracks, data: append([]byte{}, data...)}, nil
		case sectors * (SectorSize + 1):
			size := sectors * SectorSize
			return &D64{Name: name, tracks: tracks, data: append([]byte{}, data[:size]...),
				errors: append([]byte{}, data[size:]...)}, nil
		}
	}
	return nil, fmt.Errorf("%s: not a D64 image (unexpected size %d)", name, len(data))
}

// Bytes returns the image as it's stored in a D64 file
func (d *D64) Bytes() []byte {
	return append(append([]byte{}, d.data...), d.errors...)
}

// Tracks returns the number of tracks
func (d *D64) Tracks() int {
	return d.tracks
}

// Sector returns the contents of a sector. Changing them changes the image.
func (d *D64) Sector(track, sector int) []byte {
	if track < 1 || track > d.tracks || sector < 0 || sector >= SectorsPerTrack(track) {
		return nil
	}
	start := (sectorsBefore(track) + sector) * SectorSize
	return d.data[start : start+SectorSize]
}

// ErrorCode returns the DOS error code stored for a sector in the image. 1 means no error.
func (d *D64) ErrorCode(track, sector int) int {
	if d.errors == nil || d.Sector(track, sector) == nil {
		return 1
	}
	return int(d.errors[sectorsBefore(track)+sector])
}

// ID returns the two bytes identifying the disk
func (d *D64) ID() (uint8, uint8) {
	bam := d.Sector(DirTrack, 0)
	return bam[0xa2], bam[0xa3]
}

// DiskName returns the name of the disk in PETSCII
func (d *D64) DiskName() []byte {
	return trimName(d.Sector(DirTrack, 0)[0x90 : 0x90+nameLength])
}

func trimName(name []byte) []byte {
	return bytes.TrimRight(name, string([]byte{padding}))
}

// Files lists the directory
func (d *D64) Files() []File {
	var files []File
	seen := map[[2]int]bool{}
	for track, sector := DirTrack, 1; track != 0 && !seen[[2]int{track, sector}]; {
		seen[[2]int{track, sector}] = true
		block := d.Sector(track, sector)
		if block == nil {
			break
		}
		for i := 0; i < SectorSize; i += dirEntry {
			entry := block[i : i+dirEntry]
			if entry[2] == 0 {
				continue // Deleted or never used
			}
			files = append(files, File{
				Name:   trimName(entry[5 : 5+nameLength]),
				Type:   int(entry[2] & 0x07),
				Track:  int(entry[3]),
				Sector: int(entry[4]),
				Blocks: int(entry[0x1e]) | int(entry[0x1f])<<8,
			})
		}
		track, sector = int(block[0]), int(block[1])
	}
	return files
}

// ReadFile returns the contents of a file by following its chain of blocks
func (d *D64) ReadFile(f File) ([]byte, error) {
	data := []byte{}
	seen := map[[2]int]bool{}
	for track, sector := f.Track, f.Sector; ; {
		block := d.Sector(track, sector)
		if block == nil {
			return data, fmt.Errorf("%s: bad block %d/%d", f.Name, track, sector)
		}
		if seen[[2]int{track, sector}] {
			return data, fmt.Errorf("%s: blocks form a loop", f.Name)
		}
		seen[[2]int{track, sector}] = true
		if block[0] == 0 {
			// The last block. The second byte points to the last byte used.
			end := int(block[1]) + 1
			if end < 2 {
				end = 2
			}
			return append(data, block[2:end]...), nil
		}
		data = append(data, block[2:]...)
		track, sector = int(block[0]), int(block[1])
	}
}

// Format makes an empty disk with a name and a two character ID
func Format(name, id string) *D64 {
	d := &D64{Name: name, tracks: Tracks, data: make([]byte, sectorsBefore(Tracks+1)*SectorSize)}
	bam := d.Sector(DirTrack, 0)
	bam[0], bam[1], bam[2] = DirTrack, 1, 'A'
	for track := 1; track <= Tracks; track++ {
		for sector := 0; sector < SectorsPerTrack(track); sector++ {
			d.setFree(track, sector, true)
		}
	}
	d.setFree(DirTrack, 0, false)
	d.setFree(DirTrack, 1, false)
	copy(bam[0x90:0xab], bytes.Repeat([]byte{padding}, 0xab-0x90))
	copy(bam[0x90:], petscii(name, nameLength))
	copy(bam[0xa2:], petscii(id, 2))
	bam[0xa5], bam[0xa6] = '2', 'A'
	dir := d.Sector(DirTrack, 1)
	dir[1] = 0xff
	return d
}

// petscii converts a name to upper case PETSCII and cuts it to length
func petscii(s string, length int) []byte {
	s = strings.ToUpper(s)
	if len(s) > length {
		s = s[:length]
	}
	return []byte(s)
}

func (d *D64) setFree(track, sector int, free bool) {
	entry := d.Sector(DirTrack, 0)[4*track : 4*track+4]
	mask := uint8(1) << (sector & 7)
	if (entry[1+sector/8]&mask != 0) == free {
		return
	}
	entry[1+sector/8] ^= mask
	if free {
		entry[0]++
	} else {
		entry[0]--
	}
}

func (d *D64) isFree(track, sector int) bool {
	return d.Sector(DirTrack, 0)[4*track+1+sector/8]&(1<<(sector&7)) != 0
}

// allocate finds a free block, starting with the tracks closest to the directory like DOS does
func (d *D64) allocate(after [2]int) ([2]int, error) {
	var order []int
	for i := 1; i < Tracks; i++ {
		for _, t := range []int{DirTrack - i, DirTrack + i} {
			if t >= 1 && t <= Tracks {
				order = append(order, t)
			}
		}
	}
	if after[0] != 0 {
		order = append([]int{after[0]}, order...) // Stay on the same track if possible
	}
	for _, track := range order {
		n := SectorsPerTrack(track)
		for i := 0; i < n; i++ {
			sector := (after[1] + 10 + i) % n // Interleave, so that the drive has time to send each block
			if d.isFree(track, sector) {
				d.setFree(track, sector, false)
				return [2]int{track, sector}, nil
			}
		}
	}
	return [2]int{}, errors.New("disk full")
}

// AddFile writes a PRG file to the disk
func (d *D64) AddFile(name string, data []byte) error {
	// Find a free directory entry first
	var entry []byte
	dirBlock := [2]int{DirTrack, 1}
	for entry == nil {
		block := d.Sector(dirBlock[0], dirBlock[1])
		for i := 0; i < SectorSize && entry == nil; i += dirEntry {
			if block[i+2] == 0 {
				entry = block[i : i+dirEntry]
			}
		}
		if entry != nil {
			break
		}
		if block[0] == 0 {
			next, err := d.allocateDirBlock(dirBlock)
			if err != nil {
				return err
			}
			block[0], block[1] = uint8(next[0]), uint8(next[1])
		}
		dirBlock = [2]int{int(block[0]), int(block[1])}
	}

	// Write the data
	var first, prev [2]int
	blocks := 0
	for offset := 0; offset == 0 || offset < len(data); offset += blockData {
		at, err := d.allocate(prev)
		if err != nil {
			return err
		}
		if blocks == 0 {
			first = at
		} else {
			link := d.Sector(prev[0], prev[1])
			link[0], link[1] = uint8(at[0]), uint8(at[1])
		}
		block := d.Sector(at[0], at[1])
		n := copy(block[2:], data[offset:])
		block[0], block[1] = 0, uint8(n+1)
		prev = at
		blocks++
	}

	for i := 2; i < dirEntry; i++ {
		entry[i] = 0
	}
	entry[2] = fileTypePRG
	entry[3], entry[4] = uint8(first[0]), uint8(first[1])
	copy(entry[5:5+nameLength], bytes.Repeat([]byte{padding}, nameLength))
	copy(entry[5:], petscii(name, nameLength))
	entry[0x1e], entry[0x1f] = uint8(blocks), uint8(blocks>>8)
	return nil
}

func (d *D64) allocateDirBlock(after [2]int) ([2]int, error) {
	n := SectorsPerTrack(DirTrack)
	for i := 0; i < n; i++ {
		sector := (after[1] + 3 + i) % n
		if d.isFree(DirTrack, sector) {
			d.setFree(DirTrack, sector, false)
			block := d.Sector(DirTrack, sector)
			for j := range block {
				block[j] = 0
			}
			block[1] = 0xff
			return [2]int{DirTrack, sector}, nil
		}
	}
	return [2]int{}, errors.New("directory full")
}
