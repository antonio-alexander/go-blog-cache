package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	data "github.com/antonio-alexander/go-blog-cache/internal/data"

	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
)

func getCorrelationId(req *http.Request) string {
	if correlationId := req.Header.Get("Correlation-Id"); correlationId != "" {
		return correlationId
	}
	if correlationId := req.URL.Query().Get("correlation_id"); correlationId != "" {
		return correlationId
	}
	return ""
}

func empNoFromPath(r *http.Request) (int64, error) {
	if r == nil {
		return -1, pkgerrors.Must(pkgerrors.New("request is nil"))
	}
	s := r.PathValue(data.PathEmpNo)
	return strconv.ParseInt(s, 10, 64)
}

func handleResponse(writer http.ResponseWriter, err error, items ...any) error {
	var statusCode int
	var bytes []byte

	if err != nil {
		var e error

		switch {
		default:
			bytes, e = json.Marshal(&pkgerrors.ErrorCommon{
				ErrorMessage: err.Error(),
				ErrorType:    pkgerrors.ErrorTypeUnknown,
			})
			if e != nil {
				return e
			}
			statusCode = pkgerrors.ErrorTypeUnknown.StatusCode()
		case errors.Is(err, pkgerrors.ErrNotCached),
			errors.Is(err, pkgerrors.ErrNotFound),
			errors.Is(err, pkgerrors.ErrUnknown):
			err, _ := err.(*pkgerrors.ErrorCommon)
			bytes, e = json.Marshal(err)
			if e != nil {
				return e
			}
			statusCode = err.ErrorType.StatusCode()
		}
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		writer.WriteHeader(statusCode)
		if _, err := writer.Write(bytes); err != nil {
			return err
		}
		return nil
	}
	switch {
	default:
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		bytes, err = json.Marshal(items[0])
		if err != nil {
			return err
		}
		statusCode = http.StatusOK
	case len(items) <= 0:
		statusCode = http.StatusNoContent
	}
	writer.WriteHeader(statusCode)
	if _, err := writer.Write(bytes); err != nil {
		return err
	}
	return nil
}
