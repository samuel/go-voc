// Command vocconvert converts Creative Voice (VOC) files to other audio formats.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"samuelks.com/voc"
)

// encoders maps an output format name, also used as the file extension, to its encoder.
var encoders = map[string]func(io.Writer, *clip) error{
	"wav": writeWAV,
}

func main() {
	format := flag.String("format", "wav", "output `format`: wav")
	outDir := flag.String("o", ".", "output `directory`")
	split := flag.Bool("split", false, "start a new output file at each marker")
	force := flag.Bool("force", false, "overwrite existing files")
	flag.Usage = func() {
		_, _ = fmt.Fprintln(flag.CommandLine.Output(), "usage: vocconvert [flags] file.voc...")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if encoders[*format] == nil {
		slog.Error("unknown output format", "format", *format)
		os.Exit(2)
	}

	var failed bool
	for _, path := range flag.Args() {
		written, err := convert(path, *outDir, *format, *split, *force)
		for _, name := range written {
			fmt.Println(name)
		}
		if err != nil {
			slog.Error("conversion failed", "file", path, "error", err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

// convert writes the audio in the VOC file at path to outDir and returns the
// names of the files written. If decoding fails partway, the audio before the
// error is still written.
func convert(path, outDir, format string, split, force bool) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	//nolint:errcheck // The file is only read.
	defer f.Close()

	r, err := voc.NewReader(f)
	if err != nil {
		return nil, err
	}
	clips, decodeErr := decodeClips(voc.NewDecoder(r), split)
	if decodeErr == nil && len(clips) == 0 {
		return nil, errors.New("no audio found")
	}

	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	var written []string
	for i, c := range clips {
		name := base
		if len(clips) > 1 {
			name = fmt.Sprintf("%s-%02d", base, i+1)
		}
		name = filepath.Join(outDir, name+"."+format)
		if err := writeFile(name, c, encoders[format], force); err != nil {
			return written, errors.Join(decodeErr, err)
		}
		written = append(written, name)
	}
	return written, decodeErr
}

func writeFile(name string, c *clip, encode func(io.Writer, *clip) error, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(name, flags, 0o644)
	if err != nil {
		return err
	}
	return errors.Join(encode(f, c), f.Close())
}
