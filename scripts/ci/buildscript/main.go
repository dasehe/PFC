// Command buildscript prints the it87 build the CI runs in each distribution.
package main

import (
	"fmt"

	"github.com/dasehe/pfc/internal/autosetup"
)

func main() { fmt.Print(autosetup.CIBuildScript()) }
