package service

const (
	MaxWalletIDBytes       = 128
	MaxIdempotencyKeyBytes = 255
)

func validWalletID(value string) bool {
	return value != "" && len(value) <= MaxWalletIDBytes
}
