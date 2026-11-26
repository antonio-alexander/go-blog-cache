package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	pkgcontext "github.com/antonio-alexander/go-blog-cache/internal/pkg/context"
	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"

	"github.com/google/uuid"
)

func GenerateId() string {
	return uuid.Must(uuid.NewRandom()).String()
}

func DoRequest(ctx context.Context, client *http.Client, uri, method string, item any, v ...any) ([]byte, error) {
	var contentType string
	var contentLength int
	var body io.Reader

	switch d := item.(type) {
	case []byte:
		body = bytes.NewBuffer(d)
		contentLength = len(d)
		contentType = "application/json"
	case url.Values:
		switch method {
		default:
			uri = uri + "?" + d.Encode()
		case http.MethodPut, http.MethodPost, http.MethodPatch:
			body = strings.NewReader(d.Encode())
			contentType = "application/x-www-form-urlencoded"
			contentLength = len(d.Encode())
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, uri, body)
	if err != nil {
		return nil, err
	}
	request.Header.Add("Content-Type", contentType)
	request.Header.Add("Content-Length", strconv.Itoa(contentLength))
	request.Header.Add("Correlation-Id", pkgcontext.CorrelationIdFrom(ctx))
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	bytes, err := io.ReadAll(response.Body)
	defer func() {
		_ = response.Body.Close()
	}()
	if err != nil {
		return nil, err
	}
	switch response.StatusCode {
	default:
		err := &pkgerrors.ErrorCommon{}
		if err := json.Unmarshal(bytes, err); err != nil {
			return nil, &pkgerrors.ErrorCommon{
				ErrorMessage: fmt.Sprintf("status code: %d; unknown error occurred: %s",
					response.StatusCode, string(bytes)),
				ErrorType: pkgerrors.ErrorTypeUnknown,
			}
		}
		return nil, err
	case http.StatusOK, http.StatusNoContent:
		return bytes, nil
	}
}
