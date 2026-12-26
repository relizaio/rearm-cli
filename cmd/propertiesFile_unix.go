//go:build unix

/*
The MIT License (MIT)
Copyright (c) 2019 - 2026 Reliza Incorporated. https://reliza.io
*/

package cmd

import "syscall"

// openNonBlock: the open of --propertiesfile never waits, so a FIFO swapped in after the type check
// cannot block it (design CPROP-10 D6, task CPROP-21).
const openNonBlock = syscall.O_NONBLOCK
