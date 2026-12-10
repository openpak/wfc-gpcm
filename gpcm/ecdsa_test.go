package gpcm

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"math/big"
	"testing"
)

func b233Base() ecPoint {
	return ecPoint{x: new(big.Int).Set(curveGx), y: new(big.Int).Set(curveGy)}
}

func signTestECDSA(t *testing.T, priv *big.Int, hash []byte) []byte {
	t.Helper()
	e := new(big.Int).SetBytes(hash)
	for {
		k, err := rand.Int(rand.Reader, curveN)
		if err != nil || k.Sign() <= 0 {
			continue
		}
		pt := scalarMult(k, b233Base())
		if pt.inf {
			continue
		}
		r := new(big.Int).Mod(pt.x, curveN)
		if r.Sign() == 0 {
			continue
		}
		kInv := new(big.Int).ModInverse(k, curveN)
		s := new(big.Int).Mul(r, priv)
		s.Add(s, e)
		s.Mul(s, kInv)
		s.Mod(s, curveN)
		if s.Sign() == 0 {
			continue
		}
		sig := make([]byte, 60)
		copy(sig[:30], pad30(r.Bytes()))
		copy(sig[30:], pad30(s.Bytes()))
		return sig
	}
}

func TestB233CurveAndECDSA(t *testing.T) {
	g := b233Base()
	if !isOnCurve(g.x, g.y) {
		t.Fatal("generator G is not on curve")
	}
	if !scalarMult(curveN, g).inf {
		t.Fatal("n*G is not infinity")
	}
	priv, err := rand.Int(rand.Reader, new(big.Int).Sub(curveN, big.NewInt(1)))
	if err != nil {
		t.Fatal(err)
	}
	priv.Add(priv, big.NewInt(1))
	pubPt := scalarMult(priv, g)
	if pubPt.inf || !isOnCurve(pubPt.x, pubPt.y) {
		t.Fatal("derived public key off curve")
	}
	pub := append(pad30(pubPt.x.Bytes()), pad30(pubPt.y.Bytes())...)

	h := sha1.Sum([]byte("openpak b233 ecdsa test message"))
	sig := signTestECDSA(t, priv, h[:])
	if !verifyECDSA(pub, sig, h[:]) {
		t.Fatal("valid signature rejected")
	}

	// Tamper hash
	badHash := h
	badHash[0] ^= 0xff
	if verifyECDSA(pub, sig, badHash[:]) {
		t.Fatal("tampered hash accepted")
	}

	// Tamper signature
	badSig := append([]byte(nil), sig...)
	badSig[10] ^= 1
	if verifyECDSA(pub, badSig, h[:]) {
		t.Fatal("tampered signature accepted")
	}

	// Zero r or s
	zeroSig := append([]byte(nil), sig...)
	for i := 0; i < 30; i++ {
		zeroSig[i] = 0
	}
	if verifyECDSA(pub, zeroSig, h[:]) {
		t.Fatal("zero r accepted")
	}

	// Off-curve pubkey
	badPub := append([]byte(nil), pub...)
	badPub[59] ^= 1
	if verifyECDSA(badPub, sig, h[:]) {
		t.Fatal("off-curve pubkey accepted")
	}
}

func TestLoadMSPublicKeyEnv(t *testing.T) {
	pub := make([]byte, 60)
	pub[0] = 0x01
	pub[59] = 0x42
	t.Setenv("WFC_MS_PUBLIC_KEY", hex.EncodeToString(pub))
	got := loadMSPublicKey()
	if len(got) != 60 || got[0] != 0x01 || got[59] != 0x42 {
		t.Fatalf("unexpected key loaded: len=%d", len(got))
	}
	t.Setenv("WFC_MS_PUBLIC_KEY", "")
	t.Setenv("WFC_MS_PUBLIC_KEY_FILE", "/nonexistent/wfc-ms-pubkey.hex")
	if got := loadMSPublicKey(); got != nil {
		t.Fatalf("expected nil when unconfigured, got %d bytes", len(got))
	}
}
