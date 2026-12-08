package httpapi

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"agentaccount/document"
	"agentaccount/party"
	"agentaccount/payment"
)

var errInvalidMultipart = errors.New("a multipart file field named file is required")

type attachmentJSON struct {
	ID          string       `json:"id"`
	CompanyID   string       `json:"company_id"`
	OwnerType   string       `json:"owner_type"`
	OwnerID     string       `json:"owner_id"`
	Purpose     string       `json:"purpose"`
	AssetKind   string       `json:"asset_kind,omitempty"`
	Filename    string       `json:"filename"`
	MediaType   string       `json:"media_type"`
	ByteSize    int64        `json:"byte_size"`
	SHA256      string       `json:"sha256"`
	UploadedBy  string       `json:"uploaded_by"`
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
	Status      string       `json:"status"`
	ScanStatus  string       `json:"scan_status"`
	ContentURL  string       `json:"content_url"`
	WebURL      string       `json:"web_url"`
	NextActions []actionJSON `json:"next_actions"`
}

func fromAttachment(record document.Attachment) attachmentJSON {
	escapedID := url.PathEscape(record.ID)
	contentURL := "/api/v1/attachments/" + escapedID + "/content"
	return attachmentJSON{
		ID: record.ID, CompanyID: record.CompanyID, OwnerType: string(record.OwnerType), OwnerID: record.OwnerID,
		Purpose: string(record.Purpose), AssetKind: string(record.AssetKind), Filename: record.Filename,
		MediaType: record.MediaType, ByteSize: record.ByteSize, SHA256: record.SHA256, UploadedBy: record.UploadedBy,
		CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: record.UpdatedAt.UTC().Format(time.RFC3339Nano),
		Status: record.Status, ScanStatus: record.ScanStatus, ContentURL: contentURL,
		WebURL: "/attachments/" + escapedID,
		NextActions: []actionJSON{{
			Action: "download_attachment",
			Method: http.MethodGet,
			Href:   contentURL,
		}},
	}
}

func attachmentListResponse(records []document.Attachment) map[string]any {
	result := make([]attachmentJSON, len(records))
	for i, record := range records {
		result[i] = fromAttachment(record)
	}
	return map[string]any{"attachments": result, "count": len(result)}
}

func (s *Server) apiExpenseAttachments(w http.ResponseWriter, r *http.Request, actor party.Actor, expenseID string) {
	switch r.Method {
	case http.MethodGet:
		records, err := s.attachments.ListExpense(r.Context(), actor, expenseID)
		if err != nil {
			s.writeServiceError(w, r, actor, expenseID, err)
			return
		}
		writeJSON(w, http.StatusOK, attachmentListResponse(records))
	case http.MethodPost:
		record, err := s.uploadMultipart(w, r, document.EvidenceMaxBytes, func(filename string, content io.Reader) (document.Attachment, error) {
			return s.attachments.UploadExpense(r.Context(), actor, expenseID, filename, content)
		})
		if err != nil {
			s.writeServiceError(w, r, actor, expenseID, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"attachment": fromAttachment(record)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func (s *Server) apiPaymentAttachments(w http.ResponseWriter, r *http.Request, actor party.Actor, paymentID string, direction payment.Direction) {
	switch r.Method {
	case http.MethodGet:
		records, err := s.attachments.ListPayment(r.Context(), actor, paymentID, direction)
		if err != nil {
			s.writeServiceError(w, r, actor, paymentID, err)
			return
		}
		writeJSON(w, http.StatusOK, attachmentListResponse(records))
	case http.MethodPost:
		record, err := s.uploadMultipart(w, r, document.EvidenceMaxBytes, func(filename string, content io.Reader) (document.Attachment, error) {
			return s.attachments.UploadPayment(r.Context(), actor, paymentID, direction, filename, content)
		})
		if err != nil {
			s.writeServiceError(w, r, actor, paymentID, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"attachment": fromAttachment(record)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
	}
}

func (s *Server) apiCompanyAssets(w http.ResponseWriter, r *http.Request, actor party.Actor, remainder string) {
	if remainder == "" || remainder == "/" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
			return
		}
		records, err := s.attachments.ListCompanyAssets(r.Context(), actor)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		writeJSON(w, http.StatusOK, attachmentListResponse(records))
		return
	}
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) != 1 || !document.ValidAssetKind(document.AssetKind(parts[0])) {
		writeError(w, r, http.StatusNotFound, "not_found", "Company asset not found.", nil)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	kind := document.AssetKind(parts[0])
	record, err := s.uploadMultipart(w, r, document.AssetMaxBytes, func(filename string, content io.Reader) (document.Attachment, error) {
		return s.attachments.ReplaceCompanyAsset(r.Context(), actor, kind, filename, content)
	})
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"attachment": fromAttachment(record)})
}

func (s *Server) apiAttachment(w http.ResponseWriter, r *http.Request, actor party.Actor, remainder string) {
	parts := strings.Split(strings.Trim(remainder, "/"), "/")
	if len(parts) < 1 || parts[0] == "" || len(parts) > 2 || len(parts) == 2 && parts[1] != "content" {
		writeError(w, r, http.StatusNotFound, "not_found", "Attachment not found.", nil)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	id := parts[0]
	if len(parts) == 1 {
		record, err := s.attachments.Get(r.Context(), actor, id)
		if err != nil {
			s.writeServiceError(w, r, actor, "", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"attachment": fromAttachment(record)})
		return
	}
	record, file, err := s.attachments.Open(r.Context(), actor, id)
	if err != nil {
		s.writeServiceError(w, r, actor, "", err)
		return
	}
	streamAttachmentContent(w, record, file, r.URL.Query().Get("inline") == "true")
}

func streamAttachmentContent(w http.ResponseWriter, record document.Attachment, file io.ReadCloser, inline bool) {
	defer file.Close()
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	filename := mime.FormatMediaType(disposition, map[string]string{"filename": record.Filename})
	if filename == "" {
		filename = disposition + "; filename=attachment"
	}
	w.Header().Set("Content-Type", record.MediaType)
	w.Header().Set("Content-Length", strconv.FormatInt(record.ByteSize, 10))
	w.Header().Set("Content-Disposition", filename)
	w.Header().Set("Cache-Control", "no-store, max-age=0")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, file)
}

func (s *Server) uploadMultipart(w http.ResponseWriter, r *http.Request, maxBytes int64, upload func(string, io.Reader) (document.Attachment, error)) (document.Attachment, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		return document.Attachment{}, fmt.Errorf("%w: %v", errInvalidMultipart, err)
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return document.Attachment{}, errInvalidMultipart
		}
		if err != nil {
			return document.Attachment{}, err
		}
		if part.FormName() != "file" {
			n, copyErr := io.Copy(io.Discard, io.LimitReader(part, 64<<10+1))
			part.Close()
			if copyErr != nil {
				return document.Attachment{}, copyErr
			}
			if n > 64<<10 {
				return document.Attachment{}, fmt.Errorf("%w: form field is too large", errInvalidMultipart)
			}
			continue
		}
		if strings.TrimSpace(part.FileName()) == "" {
			part.Close()
			return document.Attachment{}, errInvalidMultipart
		}
		defer part.Close()
		return upload(part.FileName(), part)
	}
}

type attachmentView struct {
	ID          string
	Filename    string
	MediaType   string
	ByteSize    int64
	SHA256      string
	UploadedBy  string
	CreatedAt   string
	AssetKind   string
	ViewURL     string
	DownloadURL string
}

func attachmentViews(records []document.Attachment) []attachmentView {
	result := make([]attachmentView, len(records))
	for i, record := range records {
		viewURL := "/attachments/" + url.PathEscape(record.ID)
		result[i] = attachmentView{
			ID: record.ID, Filename: record.Filename, MediaType: record.MediaType, ByteSize: record.ByteSize,
			SHA256: record.SHA256, UploadedBy: record.UploadedBy, CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339),
			AssetKind: string(record.AssetKind), ViewURL: viewURL, DownloadURL: viewURL + "?download=true",
		}
	}
	return result
}

func openBrowserAttachment(r *http.Request) (string, io.ReadCloser, error) {
	if r.MultipartForm == nil || len(r.MultipartForm.File["file"]) != 1 {
		return "", nil, errInvalidMultipart
	}
	header := r.MultipartForm.File["file"][0]
	if strings.TrimSpace(header.Filename) == "" {
		return "", nil, errInvalidMultipart
	}
	file, err := header.Open()
	if err != nil {
		return "", nil, err
	}
	return header.Filename, file, nil
}

func (s *Server) attachmentWebRoutes(r *webRouter) {
	if s.attachments == nil {
		return
	}
	r.Get("/attachments/{id}", func(w http.ResponseWriter, req *http.Request, current session) {
		s.webAttachment(w, req, current, req.PathValue("id"))
	}).PostMultipart("/settings/company/assets/{kind}", document.AssetMaxBytes+(64<<10), func(w http.ResponseWriter, req *http.Request, current session) {
		s.webCompanyAsset(w, req, current, req.PathValue("kind"))
	})
}

func (s *Server) webExpenseAttachmentUpload(w http.ResponseWriter, r *http.Request, current session, expenseID string) {
	filename, file, err := openBrowserAttachment(r)
	if err == nil {
		defer file.Close()
		_, err = s.attachments.UploadExpense(r.Context(), current.actor, expenseID, filename, file)
	}
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	redirectWeb(w, r, "/expenses/"+url.PathEscape(expenseID)+"?uploaded=1")
}

func (s *Server) webPaymentAttachmentUpload(w http.ResponseWriter, r *http.Request, current session, paymentID string, direction payment.Direction) {
	filename, file, err := openBrowserAttachment(r)
	if err == nil {
		defer file.Close()
		_, err = s.attachments.UploadPayment(r.Context(), current.actor, paymentID, direction, filename, file)
	}
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	path := "/payments/" + url.PathEscape(paymentID)
	if direction == payment.DirectionIncoming {
		path = "/payments/incoming/" + url.PathEscape(paymentID)
	}
	redirectWeb(w, r, path+"?uploaded=1")
}

func (s *Server) webCompanyAsset(w http.ResponseWriter, r *http.Request, current session, rawKind string) {
	kind := document.AssetKind(strings.Trim(rawKind, "/"))
	if !document.ValidAssetKind(kind) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	filename, file, err := openBrowserAttachment(r)
	if err == nil {
		defer file.Close()
		_, err = s.attachments.ReplaceCompanyAsset(r.Context(), current.actor, kind, filename, file)
	}
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	redirectWeb(w, r, "/settings/company?asset="+url.QueryEscape(string(kind)))
}

func (s *Server) webAttachment(w http.ResponseWriter, r *http.Request, current session, id string) {
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	record, file, err := s.attachments.Open(r.Context(), current.actor, id)
	if err != nil {
		s.webError(w, r, current, err)
		return
	}
	streamAttachmentContent(w, record, file, r.URL.Query().Get("download") != "true")
}
