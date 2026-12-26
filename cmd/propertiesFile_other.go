//go:build !unix

/*
The MIT License (MIT)
Copyright (c) 2019 - 2026 Reliza Incorporated. https://reliza.io
*/

package cmd

// openNonBlock: no such flag here; a named pipe is refused by the type check before any open
// (design CPROP-10 D6, task CPROP-21).
const openNonBlock = 0
