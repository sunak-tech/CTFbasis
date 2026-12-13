package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
)

const instanceTokenDomainPrefix = "ctfbasis-instance-v1:"

// DeriveInstanceToken はマスターシークレットとインスタンスIDから、
// インスタンス固有の内部APIトークンを HMAC-SHA256 で派生する。
func DeriveInstanceToken(masterSecret, instanceID string) string {
	mac := hmac.New(sha256.New, []byte(masterSecret))
	mac.Write([]byte(instanceTokenDomainPrefix + instanceID))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyInstanceToken は candidateToken が instanceID 向けに派生された
// インスタンス固有トークンと一致するかを定数時間で検証する。
// いずれかの引数が空の場合は false を返す。
func VerifyInstanceToken(masterSecret, instanceID, candidateToken string) bool {
	if masterSecret == "" || instanceID == "" || candidateToken == "" {
		return false
	}
	expected := DeriveInstanceToken(masterSecret, instanceID)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(candidateToken)) == 1
}

// ConstantTimeTokenEqual は期待値と受信トークンを定数時間で比較する。
// expected が空の場合は常に false を返す。
func ConstantTimeTokenEqual(expected, actual string) bool {
	if expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) == 1
}
