package chaintx

import (
	"errors"
	"strings"

	"github.com/cosmos/go-bip39"
	"golang.org/x/text/unicode/norm"
)

// CanonicalMnemonic is the one spelling of an account's words every QoreChain
// SDK and wallet derives from: Unicode NFKD, lower case, single spaces. It
// must be a valid BIP-39 phrase with a valid checksum, so a typo never derives
// some other account. "  TEST test ... Junk " and "test test ... junk" are the
// same account.
func CanonicalMnemonic(mnemonic string) (string, error) {
	phrase := strings.ToLower(strings.Join(strings.Fields(norm.NFKD.String(mnemonic)), " "))
	if !bip39.IsMnemonicValid(phrase) {
		return "", errors.New("mnemonic: not a valid BIP-39 phrase")
	}
	if _, err := bip39.MnemonicToByteArray(phrase); err != nil {
		return "", errors.New("mnemonic: checksum does not match (a word is wrong or missing)")
	}
	return phrase, nil
}

// AsTyped is the phrase as the operator typed it, with only the line ending
// that reading a line adds taken off. Some older wallets derived the
// post-quantum key from exactly this, before they put the phrase in canonical
// form (see DerivationRawSpelling).
func AsTyped(line string) string {
	return strings.TrimRight(line, "\r\n")
}
