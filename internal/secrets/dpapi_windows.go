package secrets

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

// DPAPI (CryptProtectData) encrypts the key for the current Windows user account; the protected blob is
// kept next to the database. Pure Go through crypt32.dll, no cgo.

var (
	crypt32              = syscall.NewLazyDLL("crypt32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procProtectData      = crypt32.NewProc("CryptProtectData")
	procUnprotectData    = crypt32.NewProc("CryptUnprotectData")
	procLocalFree        = kernel32.NewProc("LocalFree")
	dpapiEntropy         = []byte("SoapDeck secrets key v1")
	cryptprotectUIForbid = uintptr(0x1)
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func blob(b []byte) *dataBlob {
	if len(b) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{cbData: uint32(len(b)), pbData: &b[0]}
}

func (d *dataBlob) bytes() []byte {
	out := make([]byte, d.cbData)
	copy(out, unsafe.Slice(d.pbData, d.cbData))
	return out
}

func dpapi(proc *syscall.LazyProc, in []byte) ([]byte, error) {
	var out dataBlob
	r, _, err := proc.Call(uintptr(unsafe.Pointer(blob(in))), 0, uintptr(unsafe.Pointer(blob(dpapiEntropy))), 0, 0, cryptprotectUIForbid, uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	return out.bytes(), nil
}

func osStores(dataDir string) []keystore {
	return []keystore{keyFile{"dpapi", filepath.Join(dataDir, "secret.key.dpapi"),
		func(key []byte) ([]byte, error) { return dpapi(procProtectData, key) },
		func(file []byte) ([]byte, error) { return dpapi(procUnprotectData, file) }}}
}
