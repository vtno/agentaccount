package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"agentaccount/document"
)

func (c *CLI) attachment(ctx context.Context, args []string) int {
	if len(args) < 1 {
		return c.usage()
	}
	switch args[0] {
	case "upload", "list":
		return c.attachmentOwnerCommand(ctx, args[0], args[1:])
	case "get", "download":
		if len(args) < 2 {
			return c.usage()
		}
		if args[0] == "get" {
			return c.attachmentGet(ctx, args[1], args[2:])
		}
		return c.attachmentDownload(ctx, args[1], args[2:])
	default:
		return c.usage()
	}
}

func attachmentOwnerPath(ownerType, ownerID, direction string) (string, error) {
	if strings.TrimSpace(ownerID) == "" {
		return "", errors.New("owner ID is required")
	}
	switch ownerType {
	case "expense":
		if direction != "" {
			return "", errors.New("direction is only valid for payment attachments")
		}
		return "/api/v1/expenses/" + url.PathEscape(ownerID) + "/attachments", nil
	case "payment":
		if direction == "" {
			direction = "outgoing"
		}
		switch direction {
		case "outgoing":
			return "/api/v1/payments/" + url.PathEscape(ownerID) + "/attachments", nil
		case "incoming":
			return "/api/v1/payments/incoming/" + url.PathEscape(ownerID) + "/attachments", nil
		default:
			return "", errors.New("direction must be incoming or outgoing")
		}
	default:
		return "", errors.New("owner type must be expense or payment")
	}
}

func (c *CLI) attachmentOwnerCommand(ctx context.Context, command string, args []string) int {
	flags := flag.NewFlagSet("attachment "+command, flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	ownerType := flags.String("owner-type", "", "expense or payment")
	ownerID := flags.String("owner-id", "", "expense or payment ID")
	direction := flags.String("direction", "", "incoming or outgoing (payment only; defaults to outgoing)")
	path := flags.String("file", "", "local file to upload")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *output != "json" || flags.NArg() != 0 || command == "upload" && strings.TrimSpace(*path) == "" || command == "list" && *path != "" {
		return c.usage()
	}
	requestPath, err := attachmentOwnerPath(*ownerType, *ownerID, *direction)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 2
	}
	if command == "list" {
		return c.request(ctx, http.MethodGet, requestPath, nil, "")
	}
	return c.uploadMultipart(ctx, requestPath, *path, document.EvidenceMaxBytes)
}

func (c *CLI) attachmentGet(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("attachment get", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(id) == "" || *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	return c.request(ctx, http.MethodGet, "/api/v1/attachments/"+url.PathEscape(id), nil, "")
}

func (c *CLI) settingsAsset(ctx context.Context, args []string) int {
	if len(args) < 1 {
		return c.usage()
	}
	if args[0] == "list" {
		flags := flag.NewFlagSet("settings asset list", flag.ContinueOnError)
		flags.SetOutput(c.Stderr)
		output := flags.String("output", "json", "output format (json)")
		if err := flags.Parse(args[1:]); err != nil {
			return 2
		}
		if *output != "json" || flags.NArg() != 0 {
			return c.usage()
		}
		return c.request(ctx, http.MethodGet, "/api/v1/settings/company/assets", nil, "")
	}
	if args[0] != "upload" || len(args) < 2 || !document.ValidAssetKind(document.AssetKind(args[1])) {
		return c.usage()
	}
	flags := flag.NewFlagSet("settings asset upload", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	path := flags.String("file", "", "local PNG or JPEG to upload")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args[2:]); err != nil {
		return 2
	}
	if strings.TrimSpace(*path) == "" || *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	requestPath := "/api/v1/settings/company/assets/" + url.PathEscape(args[1])
	return c.uploadMultipart(ctx, requestPath, *path, document.AssetMaxBytes)
}

func (c *CLI) uploadMultipart(ctx context.Context, requestPath, path string, maxBytes int64) int {
	file, err := os.Open(path)
	if err != nil {
		fmt.Fprintln(c.Stderr, "open upload:", err)
		return 2
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		fmt.Fprintln(c.Stderr, "inspect upload:", err)
		return 2
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		fmt.Fprintln(c.Stderr, "upload must be a regular file")
		return 2
	}
	if info.Size() > maxBytes {
		_ = file.Close()
		fmt.Fprintf(c.Stderr, "upload exceeds %d bytes\n", maxBytes)
		return 2
	}

	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	contentType := form.FormDataContentType()
	go func() {
		var result error
		defer func() {
			_ = file.Close()
			if result != nil {
				_ = writer.CloseWithError(result)
				return
			}
			_ = writer.Close()
		}()
		var part io.Writer
		part, result = form.CreateFormFile("file", filepath.Base(path))
		if result != nil {
			return
		}
		var written int64
		written, result = io.Copy(part, io.LimitReader(file, maxBytes+1))
		if result == nil && written > maxBytes {
			result = document.ErrFileTooLarge
		}
		if result != nil {
			return
		}
		result = form.Close()
	}()
	response, err := c.doContentRequest(ctx, http.MethodPost, requestPath, reader, contentType, "", "application/json")
	if err != nil {
		_ = reader.CloseWithError(err)
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	return c.responseResult(response)
}

func (c *CLI) attachmentDownload(ctx context.Context, id string, args []string) int {
	flags := flag.NewFlagSet("attachment download", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	path := flags.String("file", "", "local attachment destination (must not exist)")
	output := flags.String("output", "json", "output format (json)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(*path) == "" || *output != "json" || flags.NArg() != 0 {
		return c.usage()
	}
	if info, err := os.Stat(*path); err == nil {
		if info.IsDir() {
			fmt.Fprintln(c.Stderr, "destination is a directory")
			return 2
		}
		fmt.Fprintln(c.Stderr, "destination already exists")
		return 5
	} else if !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(c.Stderr, "inspect destination:", err)
		return 2
	}

	response, err := c.doRequest(ctx, http.MethodGet, "/api/v1/attachments/"+url.PathEscape(id)+"/content", nil, "", "application/pdf, image/png, image/jpeg")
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
	if err != nil || mediaType != "application/pdf" && mediaType != "image/png" && mediaType != "image/jpeg" {
		fmt.Fprintln(c.Stderr, "server returned unsupported attachment content")
		return 1
	}
	if response.ContentLength > document.EvidenceMaxBytes {
		fmt.Fprintln(c.Stderr, "attachment response exceeds 10 MiB")
		return 1
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, document.EvidenceMaxBytes+1))
	if err != nil {
		fmt.Fprintln(c.Stderr, "read response:", err)
		return 1
	}
	if int64(len(data)) > document.EvidenceMaxBytes {
		fmt.Fprintln(c.Stderr, "attachment response exceeds 10 MiB")
		return 1
	}
	if err := document.ValidateContent(mediaType, bytes.NewReader(data)); err != nil {
		fmt.Fprintln(c.Stderr, "server returned invalid attachment:", err)
		return 1
	}
	_, parameters, _ := mime.ParseMediaType(response.Header.Get("Content-Disposition"))
	filename := strings.TrimSpace(parameters["filename"])
	if filename == "" {
		filename = "attachment"
	}

	file, err := os.OpenFile(*path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Fprintln(c.Stderr, "destination already exists")
			return 5
		}
		fmt.Fprintln(c.Stderr, "create attachment:", err)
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
		fmt.Fprintln(c.Stderr, "write attachment:", err)
		return 1
	}
	remove = false
	metadata := struct {
		AttachmentID string `json:"attachment_id"`
		Filename     string `json:"filename"`
		Path         string `json:"path"`
		MediaType    string `json:"media_type"`
		Bytes        int    `json:"bytes"`
		SHA256       string `json:"sha256"`
		WebURL       string `json:"web_url"`
	}{
		AttachmentID: id, Filename: filename, Path: *path, MediaType: mediaType,
		Bytes: len(data), SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), WebURL: "/attachments/" + url.PathEscape(id),
	}
	if err := json.NewEncoder(c.Stdout).Encode(metadata); err != nil {
		fmt.Fprintln(c.Stderr, "write output:", err)
		return 1
	}
	return 0
}
