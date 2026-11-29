package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

const maxPDFSize = 16 << 20

type pdfDownloadOptions struct {
	apiPath   string
	webURL    string
	sales     bool
	allowCopy bool
}

func (c *CLI) purchasePDF(ctx context.Context, id string, args []string) int {
	return c.downloadPDF(ctx, id, args, pdfDownloadOptions{
		apiPath: "/api/v1/purchase-orders/" + url.PathEscape(id) + "/pdf",
		webURL:  "/purchases/" + id,
	})
}

func (c *CLI) salesPDF(ctx context.Context, id string, args []string) int {
	return c.downloadPDF(ctx, id, args, pdfDownloadOptions{
		apiPath: "/api/v1/sales/" + url.PathEscape(id) + "/pdf",
		webURL:  "/sales/" + id, sales: true, allowCopy: true,
	})
}

func (c *CLI) downloadPDF(ctx context.Context, id string, args []string, options pdfDownloadOptions) int {
	flags := flag.NewFlagSet("pdf", flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	path := flags.String("file", "", "local PDF destination (must not exist)")
	output := flags.String("output", "json", "output format (json)")
	copy := new(bool)
	if options.allowCopy {
		copy = flags.Bool("copy", false, "download the designated copy")
	}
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

	requestPath := options.apiPath
	if *copy {
		requestPath += "?copy=true"
	}
	response, err := c.doRequest(ctx, http.MethodGet, requestPath, nil, "", "application/pdf")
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
	if err != nil || mediaType != "application/pdf" {
		fmt.Fprintln(c.Stderr, "server returned non-PDF content")
		return 1
	}
	if response.ContentLength > maxPDFSize {
		fmt.Fprintln(c.Stderr, "PDF response exceeds 16 MiB")
		return 1
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPDFSize+1))
	if err != nil {
		fmt.Fprintln(c.Stderr, "read response:", err)
		return 1
	}
	if len(data) > maxPDFSize {
		fmt.Fprintln(c.Stderr, "PDF response exceeds 16 MiB")
		return 1
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		fmt.Fprintln(c.Stderr, "server returned invalid PDF signature")
		return 1
	}
	_, parameters, err := mime.ParseMediaType(response.Header.Get("Content-Disposition"))
	if err != nil || strings.TrimSpace(parameters["filename"]) == "" {
		fmt.Fprintln(c.Stderr, "server returned no PDF filename")
		return 1
	}

	file, err := os.OpenFile(*path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Fprintln(c.Stderr, "destination already exists")
			return 5
		}
		fmt.Fprintln(c.Stderr, "create PDF:", err)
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
		fmt.Fprintln(c.Stderr, "write PDF:", err)
		return 1
	}
	remove = false
	digest := sha256.Sum256(data)
	sha := hex.EncodeToString(digest[:])
	filename := parameters["filename"]
	if options.sales {
		metadata := struct {
			SalesDocumentID string `json:"sales_document_id"`
			Filename        string `json:"filename"`
			Path            string `json:"path"`
			Bytes           int    `json:"bytes"`
			SHA256          string `json:"sha256"`
			WebURL          string `json:"web_url"`
			Copy            bool   `json:"copy"`
		}{SalesDocumentID: id, Filename: filename, Path: *path, Bytes: len(data), SHA256: sha, WebURL: options.webURL, Copy: *copy}
		if err := json.NewEncoder(c.Stdout).Encode(metadata); err != nil {
			fmt.Fprintln(c.Stderr, "write output:", err)
			return 1
		}
		return 0
	}
	metadata := struct {
		PurchaseOrderID string `json:"purchase_order_id"`
		Filename        string `json:"filename"`
		Path            string `json:"path"`
		Bytes           int    `json:"bytes"`
		SHA256          string `json:"sha256"`
		WebURL          string `json:"web_url"`
	}{PurchaseOrderID: id, Filename: filename, Path: *path, Bytes: len(data), SHA256: sha, WebURL: options.webURL}
	if err := json.NewEncoder(c.Stdout).Encode(metadata); err != nil {
		fmt.Fprintln(c.Stderr, "write output:", err)
		return 1
	}
	return 0
}
