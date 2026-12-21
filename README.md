# Gommodore 64

 ![Splash Screen](/doc/pacman.gif)

This is an attempt at emulating the iconic Commodore 64 in Go. It is 
currently very much a work in progress and contributions are appreciated.

## Design

### CPU
The most notable feature of this emulator is that it attempts to be
clock cycle correct. That is, instead of emulating an instruction as 
a single unit and then delaying execution for the corresponding number of 
cycles, we emulate every clock cycle separately. While this approach makes 
the CPU emulation a bit (but not much) more complex, it makes the 
emulation of e.g. the VIC-II chip *vastly* more straightforward.

Although the 6510 wasn't a microcode-based CPU, we have implemented the 
emulation as a microcode machine as this turned out to be a lot easier
than a state machine-approach.

### Performance
Great care has been taken to make the emulation as allocation-less as 
possible. Unfortunately, due to the design of the OpenGL libraries we're
using, we are currently not able to keep it 100% allocation-less, so you 
may experience occasional dips in FPS and (very rare) dropped frames when 
garbage collection occurs. 

## What works
* CPU emulation passes Klaus' test suite
* Boots BASIC without problems and seems to run BASIC programs just fine
* Correct(?) timing of bad lines etc.
* Most of VIC-II seems to work (including sprites)
* SID emulation, 6581 (default) and 8580. Select with `-sid`. Sound output is Windows only. Try `demos/sound.a65`!

* Loading from tape
* A 1541 disk drive, emulated all the way down to the bits on the disk. Reading only, for now.

### Tapes
Use `-tapefile` to insert a tape image and then type `LOAD` as usual. TAP, T64 and PRG files are supported.

* `-tapemode fast` is the default and loads nearly instantly. Programs coming with their own
  turbo loader still have to load at their original speed. `LOAD"NAME"` also finds files in the folder of the
  tape image, and `-tapefile` can also point to a folder.
* `-tapemode native` emulates the tape hardware all the way and is every bit as slow as you remember.

PLAY is pressed automatically when the computer wants to load something. Use F9 for play, F10 for stop and F11
to rewind. If there are no more programs on the tape, it's rewound automatically.

### Disks
Use `-disk` to put a D64 image in a 1541 drive, device 8, and then type `LOAD"$",8` or `LOAD"*",8,1` as usual.
Give `-disk` more than once for programs that come on several disks or sides, and press F12 to change disks.
The title of the window shows a dot when the drive's light is on.

The drive is a computer of its own, running its own ROM, so programs that send their own code to the drive
work too. The 1541 ROM isn't included. Put these two files in the `roms` folder:

* `1540-c000.325302-01.bin`
* `1541-e000.901229-05.bin`

Known limitations:
* Disks are write protected, since writing isn't supported yet.
* G64 images aren't supported.

## Left to do
* Sound output on Linux and Mac
* More flexible (and usable) keyboard mapping
* Writing to disk, and G64 images
* Saving to tape
* Memory image loading and saving
* NTSC mode
