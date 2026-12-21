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
	"github.com/prydin/emu6502/disk"
	"github.com/prydin/emu6502/drive"
)

// AttachDrive connects a 1541 as device 8. It needs the 1541 ROM in the roms folder.
func (c *Commodore64) AttachDrive() error {
	if c.Drive != nil {
		return nil
	}
	d, err := drive.New(drive.ROMLow, drive.ROMHigh)
	if err != nil {
		return err
	}
	d.SetHostClock(drive.HostClockPAL)
	c.Serial.Connect(d, 8)
	d.Reset()
	c.Drive = d
	return nil
}

// InsertDisk puts a disk image in the drive, attaching a drive first if needed
func (c *Commodore64) InsertDisk(path string) error {
	image, err := disk.Load(path)
	if err != nil {
		return err
	}
	if err := c.AttachDrive(); err != nil {
		return err
	}
	c.Drive.Insert(image)
	return nil
}
