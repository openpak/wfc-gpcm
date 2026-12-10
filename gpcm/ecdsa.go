package gpcm

import (
	"crypto/subtle"
	"math/big"
)

// Clean-room NIST B-233 (sect233r1) ECDSA verification over GF(2^233)
// with irreducible polynomial f(z) = z^233 + z^74 + 1 and curve y^2 + xy = x^3 + x^2 + b.
var (
	poly233 = func() *big.Int {
		p := new(big.Int).SetBit(new(big.Int), 233, 1)
		p.SetBit(p, 74, 1)
		p.SetBit(p, 0, 1)
		return p
	}()
	curveB, _ = new(big.Int).SetString("0066647ede6c332c7f8c0923bb58213b333b20e9ce4281fe115f7d8f90ad", 16)
	curveN, _ = new(big.Int).SetString("01000000000000000000000000000013e974e72f8a6922031d2603cfe0d7", 16)
	curveGx, _ = new(big.Int).SetString("00fac9dfcbac8313bb2139f1bb755fef65bc391f8b36f8f8eb7371fd558b", 16)
	curveGy, _ = new(big.Int).SetString("01006a08a41903350678e58528bebf8a0beff867a7ca36716f7e01f81052", 16)
)

type ecPoint struct {
	x, y *big.Int
	inf  bool
}

func gfAdd(a, b *big.Int) *big.Int {
	return new(big.Int).Xor(a, b)
}

func gfMul(a, b *big.Int) *big.Int {
	res := new(big.Int)
	cur := new(big.Int).Set(a)
	for i := 0; i < 233; i++ {
		if b.Bit(i) != 0 {
			res.Xor(res, cur)
		}
		cur.Lsh(cur, 1)
		if cur.Bit(233) != 0 {
			cur.Xor(cur, poly233)
		}
	}
	return res
}

func gfSq(a *big.Int) *big.Int {
	return gfMul(a, a)
}

func gfInv(a *big.Int) *big.Int {
	if a.Sign() == 0 {
		return new(big.Int)
	}
	// Fermat's little theorem in GF(2^233): a^(-1) = a^(2^233 - 2)
	sq := gfSq(a)
	res := new(big.Int).Set(sq)
	for i := 2; i < 233; i++ {
		sq = gfSq(sq)
		res = gfMul(res, sq)
	}
	return res
}

func isOnCurve(x, y *big.Int) bool {
	if x == nil || y == nil || x.Sign() < 0 || y.Sign() < 0 || x.BitLen() > 233 || y.BitLen() > 233 {
		return false
	}
	if x.Sign() == 0 && y.Sign() == 0 {
		return false
	}
	// y^2 + xy == x^3 + x^2 + b
	y2 := gfSq(y)
	xy := gfMul(x, y)
	lhs := gfAdd(y2, xy)

	x2 := gfSq(x)
	x3 := gfMul(x2, x)
	rhs := gfAdd(gfAdd(x3, x2), curveB)
	return lhs.Cmp(rhs) == 0
}

func pointDouble(p ecPoint) ecPoint {
	if p.inf || p.x.Sign() == 0 {
		return ecPoint{inf: true}
	}
	lambda := gfAdd(p.x, gfMul(p.y, gfInv(p.x)))
	// x3 = lambda^2 + lambda + a (a = 1)
	x3 := gfAdd(gfSq(lambda), lambda)
	x3.SetBit(x3, 0, x3.Bit(0)^1)
	// y3 = x1^2 + (lambda + 1) * x3
	lam1 := new(big.Int).Set(lambda)
	lam1.SetBit(lam1, 0, lam1.Bit(0)^1)
	y3 := gfAdd(gfSq(p.x), gfMul(lam1, x3))
	return ecPoint{x: x3, y: y3}
}

func pointAdd(p, q ecPoint) ecPoint {
	if p.inf {
		return q
	}
	if q.inf {
		return p
	}
	if p.x.Cmp(q.x) == 0 {
		if p.y.Cmp(q.y) == 0 {
			return pointDouble(p)
		}
		return ecPoint{inf: true}
	}
	num := gfAdd(p.y, q.y)
	den := gfAdd(p.x, q.x)
	lambda := gfMul(num, gfInv(den))
	x3 := gfAdd(gfAdd(gfSq(lambda), lambda), gfAdd(p.x, q.x))
	x3.SetBit(x3, 0, x3.Bit(0)^1)
	y3 := gfAdd(gfAdd(gfMul(lambda, gfAdd(p.x, x3)), x3), p.y)
	return ecPoint{x: x3, y: y3}
}

func scalarMult(k *big.Int, base ecPoint) ecPoint {
	res := ecPoint{inf: true}
	for i := k.BitLen() - 1; i >= 0; i-- {
		res = pointDouble(res)
		if k.Bit(i) != 0 {
			res = pointAdd(res, base)
		}
	}
	return res
}

func verifyECDSA(publicKey []byte, signature []byte, hash []byte) bool {
	if len(publicKey) != 60 || len(signature) != 60 || len(hash) == 0 {
		return false
	}
	r := new(big.Int).SetBytes(signature[0x00:0x1E])
	s := new(big.Int).SetBytes(signature[0x1E:0x3C])
	if r.Sign() <= 0 || r.Cmp(curveN) >= 0 || s.Sign() <= 0 || s.Cmp(curveN) >= 0 {
		return false
	}
	qx := new(big.Int).SetBytes(publicKey[0:30])
	qy := new(big.Int).SetBytes(publicKey[30:60])
	if !isOnCurve(qx, qy) {
		return false
	}
	e := new(big.Int).SetBytes(hash)
	sInv := new(big.Int).ModInverse(s, curveN)
	if sInv == nil {
		return false
	}
	u1 := new(big.Int).Mul(e, sInv)
	u1.Mod(u1, curveN)
	u2 := new(big.Int).Mul(r, sInv)
	u2.Mod(u2, curveN)

	g := ecPoint{x: new(big.Int).Set(curveGx), y: new(big.Int).Set(curveGy)}
	q := ecPoint{x: qx, y: qy}
	rPt := pointAdd(scalarMult(u1, g), scalarMult(u2, q))
	if rPt.inf || rPt.x == nil {
		return false
	}
	rx := new(big.Int).Mod(rPt.x, curveN)
	return subtle.ConstantTimeCompare(pad30(rx.Bytes()), pad30(r.Bytes())) == 1
}

func pad30(b []byte) []byte {
	if len(b) >= 30 {
		return b[len(b)-30:]
	}
	out := make([]byte, 30)
	copy(out[30-len(b):], b)
	return out
}
