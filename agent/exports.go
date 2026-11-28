package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const (
	xlsxMediaType          = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	maxExportDownloadBytes = 128 << 20
)

func (c *CLI) export(ctx context.Context, args []string) int {
	if len(args) < 1 {
		return c.usage()
	}
	switch args[0] {
	case "preview", "create":
		return c.exportBuild(ctx, args[0], args[1:])
	case "get":
		if len(args) < 2 {
			return c.usage()
		}
		return c.exportGet(ctx, args[1], args[2:])
	case "download":
		if len(args) < 2 {
			return c.usage()
		}
		return c.exportDownload(ctx, args[1], args[2:])
	default:
		return c.usage()
	}
}

func (c *CLI) exportBuild(ctx context.Context, command string, args []string) int {
	flags := flag.NewFlagSet("export "+command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	input := flags.String("input", "", "JSON export filters file, or - for stdin")
	key := flags.String("idempotency-key", "", "company-scoped idempotency key (create only)")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || *input == "" || flags.NArg() != 0 || command == "preview" && *key != "" || command == "create" && strings.TrimSpace(*key) == "" {
		return c.usage()
	}
	body, err := c.readInput(*input)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	path := "/api/v1/exports"
	if command == "preview" {
		path += "/preview"
		*key = ""
	}
	return c.request(ctx, http.MethodPost, path, body, *key)
}

func (c *CLI) exportGet(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("export get", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(id) == "" || *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	return c.request(ctx, http.MethodGet, "/api/v1/exports/"+url.PathEscape(id), nil, "")
}

func (c *CLI) exportDownload(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("export download", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	path := flags.String("file", "", "local XLSX destination (must not exist)")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(*path) == "" || *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	if _, err := os.Stat(*path); err == nil {
		fmt.Fprintln(c.Stderr, "destination already exists")
		return 5
	} else if !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(c.Stderr, "inspect destination:", err)
		return 2
	}
	response, err := c.doRequest(ctx, http.MethodGet, "/api/v1/exports/"+url.PathEscape(id)+"/content", nil, "", xlsxMediaType)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20))
		if readErr != nil {
			fmt.Fprintln(c.Stderr, "read response:", readErr)
			return 1
		}
		return c.responseError(response, body)
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != xlsxMediaType {
		fmt.Fprintln(c.Stderr, "server returned unsupported export content")
		return 1
	}
	if response.ContentLength > maxExportDownloadBytes {
		fmt.Fprintln(c.Stderr, "export response exceeds 128 MiB")
		return 1
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxExportDownloadBytes+1))
	if err != nil {
		fmt.Fprintln(c.Stderr, "read response:", err)
		return 1
	}
	if len(data) > maxExportDownloadBytes {
		fmt.Fprintln(c.Stderr, "export response exceeds 128 MiB")
		return 1
	}
	checksum := fmt.Sprintf("%x", sha256.Sum256(data))
	if expected := response.Header.Get("X-Checksum-Sha256"); expected == "" || expected != checksum {
		fmt.Fprintln(c.Stderr, "export checksum does not match job metadata")
		return 1
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || !xlsxArchive(archive) {
		fmt.Fprintln(c.Stderr, "server returned an invalid XLSX archive")
		return 1
	}
	_, parameters, _ := mime.ParseMediaType(response.Header.Get("Content-Disposition"))
	filename := strings.TrimSpace(parameters["filename"])
	if filename == "" {
		filename = "accountant-export.xlsx"
	}
	file, err := os.OpenFile(*path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Fprintln(c.Stderr, "destination already exists")
			return 5
		}
		fmt.Fprintln(c.Stderr, "create export:", err)
		return 2
	}
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(*path)
		}
	}()
	written, writeErr := file.Write(data)
	if writeErr == nil && written != len(data) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		err = file.Close()
	} else {
		err = writeErr
		_ = file.Close()
	}
	if err != nil {
		fmt.Fprintln(c.Stderr, "write export:", err)
		return 1
	}
	remove = false
	if err := json.NewEncoder(c.Stdout).Encode(map[string]any{
		"export_id": id, "filename": filename, "path": *path, "media_type": mediaType,
		"bytes": len(data), "sha256": checksum, "web_url": "/exports/" + url.PathEscape(id),
	}); err != nil {
		fmt.Fprintln(c.Stderr, "write output:", err)
		return 1
	}
	return 0
}

func xlsxArchive(archive *zip.Reader) bool {
	if archive == nil {
		return false
	}
	required := map[string]bool{"[Content_Types].xml": false, "xl/workbook.xml": false}
	for _, file := range archive.File {
		if _, ok := required[file.Name]; ok {
			required[file.Name] = true
		}
	}
	return required["[Content_Types].xml"] && required["xl/workbook.xml"]
}
