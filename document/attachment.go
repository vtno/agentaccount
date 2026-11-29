package document

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	EvidenceMaxBytes  int64 = 10 << 20
	AssetMaxBytes     int64 = 2 << 20
	maxImageDimension int   = 16384
	maxImagePixels    int64 = 40_000_000
)

var (
	ErrInvalidMedia = errors.New("unsupported or invalid attachment content")
	ErrFileTooLarge = errors.New("attachment exceeds size limit")
)

type OwnerType string

const (
	OwnerExpense OwnerType = "expense"
	OwnerPayment OwnerType = "payment"
	OwnerCompany OwnerType = "company_profile"
)

type Purpose string

const (
	PurposeSupplierDocument Purpose = "supplier_document"
	PurposePaymentEvidence  Purpose = "payment_evidence"
	PurposeCompanyAsset     Purpose = "company_asset"
	PurposeOther            Purpose = "other"
)

type AssetKind string

const (
	AssetLogo      AssetKind = "logo"
	AssetSignature AssetKind = "signature"
	AssetStamp     AssetKind = "stamp"
)

type Attachment struct {
	ID         string
	CompanyID  string
	OwnerType  OwnerType
	OwnerID    string
	Purpose    Purpose
	AssetKind  AssetKind
	StorageKey string
	Filename   string
	MediaType  string
	ByteSize   int64
	SHA256     string
	UploadedBy string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Status     string
	ScanStatus string
}

type StoredFile struct {
	ByteSize int64
	SHA256   string
}

type AssetImage struct {
	MediaType string
	Data      []byte
}

type DocumentAssets struct {
	Logo      AssetImage
	Signature AssetImage
	Stamp     AssetImage
}

type FileStore interface {
	Save(context.Context, string, io.Reader, int64) (StoredFile, error)
	Open(context.Context, string) (io.ReadCloser, error)
	Remove(context.Context, string) error
}

func ValidAssetKind(kind AssetKind) bool {
	return kind == AssetLogo || kind == AssetSignature || kind == AssetStamp
}

func DetectMediaType(prefix []byte, asset bool) (string, error) {
	mediaType := http.DetectContentType(prefix)
	if semicolon := strings.IndexByte(mediaType, ';'); semicolon >= 0 {
		mediaType = mediaType[:semicolon]
	}
	if asset {
		if mediaType != "image/png" && mediaType != "image/jpeg" {
			return "", ErrInvalidMedia
		}
		return mediaType, nil
	}
	if mediaType != "application/pdf" && mediaType != "image/png" && mediaType != "image/jpeg" {
		return "", ErrInvalidMedia
	}
	return mediaType, nil
}

func ValidateContent(mediaType string, source io.Reader) error {
	switch mediaType {
	case "image/png", "image/jpeg":
		content, err := io.ReadAll(io.LimitReader(source, EvidenceMaxBytes+1))
		if err != nil {
			return err
		}
		if int64(len(content)) > EvidenceMaxBytes {
			return ErrFileTooLarge
		}
		config, format, err := image.DecodeConfig(bytes.NewReader(content))
		if err != nil || (mediaType == "image/png" && format != "png") || (mediaType == "image/jpeg" && format != "jpeg") {
			return fmt.Errorf("%w: invalid image", ErrInvalidMedia)
		}
		if config.Width <= 0 || config.Height <= 0 || config.Width > maxImageDimension || config.Height > maxImageDimension ||
			int64(config.Width)*int64(config.Height) > maxImagePixels {
			return fmt.Errorf("%w: image dimensions exceed limit", ErrInvalidMedia)
		}
		if _, _, err := image.Decode(bytes.NewReader(content)); err != nil {
			return fmt.Errorf("%w: invalid image", ErrInvalidMedia)
		}
		return nil
	case "application/pdf":
		content, err := io.ReadAll(io.LimitReader(source, EvidenceMaxBytes+1))
		if err != nil {
			return err
		}
		if int64(len(content)) > EvidenceMaxBytes {
			return ErrFileTooLarge
		}
		if !bytes.HasPrefix(content, []byte("%PDF-")) || !bytes.Contains(content, []byte("%%EOF")) {
			return fmt.Errorf("%w: invalid PDF", ErrInvalidMedia)
		}
		if err := validatePDFObjects(content, 0, &pdfValidationBudget{}); err != nil {
			return err
		}
		return nil
	default:
		return ErrInvalidMedia
	}
}
