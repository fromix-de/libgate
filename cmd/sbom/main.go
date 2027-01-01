// Command sbom writes the bill of materials of a FROMIX program or of an
// installation medium. The builds of the products and of gateOS run it.
//
//	sbom program -name N -version V -out FILE PROGRAM
//	sbom medium -name N -version V -release R -out FILE -packages LIST
//	     [-program NAME=FILE ...] SET ...
//
// The packages of LIST and the sets are read from their files, the packages
// from the directory of LIST.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fromix-de/libgate/sbom"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sbom:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: sbom program | medium, see the source")
	}
	set := flag.NewFlagSet(args[0], flag.ContinueOnError)
	name, version := set.String("name", "", "name"), set.String("version", "", "version")
	out := set.String("out", "", "file to write")
	release := set.String("release", "", "OpenBSD release")
	list := set.String("packages", "", "list of the package files")
	var programs [][2]string
	set.Func("program", "NAME=FILE of a program on the medium", func(v string) error {
		name, file, ok := strings.Cut(v, "=")
		if !ok {
			return errors.New("not NAME=FILE")
		}
		programs = append(programs, [2]string{name, file})
		return nil
	})
	if err := set.Parse(args[1:]); err != nil {
		return err
	}
	if *name == "" || *version == "" || *out == "" {
		return errors.New("-name, -version and -out are required")
	}
	var primary sbom.Component
	var err error
	switch args[0] {
	case "program":
		if set.NArg() != 1 {
			return errors.New("give one program")
		}
		primary, err = sbom.Program(set.Arg(0), *name, *version)
	case "medium":
		primary, err = medium(*name, *version, *release, *list, programs, set.Args())
	default:
		err = fmt.Errorf("unknown command %q", args[0])
	}
	if err != nil {
		return err
	}
	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	return errors.Join(sbom.Write(f, primary, time.Now()), f.Close())
}

func medium(name, version, release, list string, programs [][2]string, sets []string) (sbom.Component, error) {
	c := sbom.Component{Type: sbom.Firmware, Name: name, Version: version, Creator: sbom.Creator,
		License: "LicenseRef-fromix-collection", Complete: true}
	if release == "" || list == "" || len(sets) == 0 {
		return c, errors.New("a medium needs -release, -packages and the sets")
	}
	base := sbom.Base(release, nil)
	for _, file := range sets {
		part, err := sbom.FileComponent(sbom.Component{Type: sbom.File, Name: filepath.Base(file), Version: release,
			Creator: base.Creator, License: base.License, Archive: strings.HasSuffix(file, ".tgz"),
			Executable: strings.HasPrefix(filepath.Base(file), "bsd")}, file)
		if err != nil {
			return c, err
		}
		base.Parts = append(base.Parts, part)
	}
	c.Parts = append(c.Parts, base)
	f, err := os.Open(list)
	if err != nil {
		return c, err
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		file := strings.TrimSpace(lines.Text())
		if file == "" {
			continue
		}
		part, err := sbom.Package(file, release)
		if err != nil {
			return c, err
		}
		part.Archive = true
		if part, err = sbom.FileComponent(part, filepath.Join(filepath.Dir(list), file)); err != nil {
			return c, err
		}
		c.Parts = append(c.Parts, part)
	}
	if err = lines.Err(); err != nil {
		return c, err
	}
	for _, p := range programs {
		part, err := sbom.Program(p[1], p[0], version)
		if err != nil {
			return c, err
		}
		c.Parts = append(c.Parts, part)
	}
	return c, nil
}
