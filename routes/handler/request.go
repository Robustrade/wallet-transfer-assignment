package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

const maxTransferBodyBytes = 16 << 10 // 16 KiB

func DecodeJSON[T any](w http.ResponseWriter, body io.ReadCloser) (T, error) {
	var value T

	decoder := json.NewDecoder(http.MaxBytesReader(w, body, maxTransferBodyBytes))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&value); err != nil {
		return value, err
	}

	var extra any
	switch err := decoder.Decode(&extra); {
	case errors.Is(err, io.EOF):
		return value, nil
	case err != nil:
		return value, err
	default:
		return value, errors.New("unexpected trailing JSON value")
	}
}
