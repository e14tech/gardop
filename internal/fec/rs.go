package fec

import (
	"errors"
	"fmt"
	"sync"
)

const rsN = 255 // mother codeword length of RS over GF(256)

// Errors reported by the Reed-Solomon codec.
var (
	ErrInvalidRSLen   = errors.New("fec: invalid Reed-Solomon parity length")
	ErrInvalidDataLen = errors.New("fec: invalid Reed-Solomon data length")
	ErrTooManyErrors  = errors.New("fec: Reed-Solomon errors exceed correction capacity")
)

// Common ARDOP parity lengths. 50 is used by 4FSK.2000.600S; each 600-baud
// long-frame block also uses 50 parity bytes.
var ARDOPParityLengths = []int{2, 4, 8, 16, 32, 36, 48, 50, 64}

type rsCodec struct {
	rslen int
	kk    int
	gg    []int // generator in index form, length rslen+1
}

var (
	codecMu sync.Mutex
	codecs  = map[int]*rsCodec{}
)

func getCodec(rslen int) (*rsCodec, error) {
	if rslen < 1 || rslen > 128 || rslen >= rsN {
		return nil, fmt.Errorf("%w: %d", ErrInvalidRSLen, rslen)
	}
	codecMu.Lock()
	defer codecMu.Unlock()
	if c, ok := codecs[rslen]; ok {
		return c, nil
	}
	c := &rsCodec{rslen: rslen, kk: rsN - rslen, gg: rsGeneratorIndex(rslen)}
	codecs[rslen] = c
	return c, nil
}

// rsGeneratorIndex builds g(x) = Π_{i=1}^{rslen} (x + α^i) and stores
// coefficients in index form, matching the ARDOP / Rockliff encoder.
func rsGeneratorIndex(rslen int) []int {
	gg := make([]int, rslen+1)
	gg[0] = 2 // α
	gg[1] = 1 // g(x) = x + α
	for i := 2; i <= rslen; i++ {
		gg[i] = 1
		for j := i - 1; j > 0; j-- {
			if gg[j] != 0 {
				gg[j] = gg[j-1] ^ int(gfExp[(int(gfLog[gg[j]])+i)%255])
			} else {
				gg[j] = gg[j-1]
			}
		}
		gg[0] = int(gfExp[(int(gfLog[gg[0]])+i)%255])
	}
	for i := 0; i <= rslen; i++ {
		gg[i] = int(gfLog[gg[i]])
	}
	return gg
}

// EncodeRS returns data with rslen systematic Reed-Solomon parity bytes appended.
// Shortened ARDOP blocks are encoded as a 255-symbol mother code with leading zeros.
func EncodeRS(data []byte, rslen int) ([]byte, error) {
	c, err := getCodec(rslen)
	if err != nil {
		return nil, err
	}
	if len(data)+rslen > rsN {
		return nil, fmt.Errorf("%w: data %d + parity %d > %d", ErrInvalidDataLen, len(data), rslen, rsN)
	}
	padded := make([]int, c.kk)
	copyAt := c.kk - len(data)
	for i, b := range data {
		padded[copyAt+i] = int(b)
	}
	parity := c.encode(padded)
	out := make([]byte, len(data)+rslen)
	copy(out, data)
	for i := 0; i < rslen; i++ {
		out[len(data)+i] = byte(parity[i])
	}
	return out, nil
}

func (c *rsCodec) encode(data []int) []int {
	bb := make([]int, c.rslen)
	for i := c.kk - 1; i >= 0; i-- {
		feedback := data[i] ^ bb[c.rslen-1]
		if feedback != 0 {
			fb := int(gfLog[feedback])
			for j := c.rslen - 1; j > 0; j-- {
				bb[j] = bb[j-1] ^ int(gfExp[(c.gg[j]+fb)%255])
			}
			bb[0] = int(gfExp[(c.gg[0]+fb)%255])
		} else {
			for j := c.rslen - 1; j > 0; j-- {
				bb[j] = bb[j-1]
			}
			bb[0] = 0
		}
	}
	return bb
}

// DecodeRS corrects up to rslen/2 byte errors in a systematic codeword
// (data || parity). It returns the corrected data (parity stripped) and the
// number of bytes corrected. If the error count exceeds capacity, the
// original data is returned with ErrTooManyErrors.
func DecodeRS(codeword []byte, rslen int) ([]byte, int, error) {
	c, err := getCodec(rslen)
	if err != nil {
		return nil, 0, err
	}
	if len(codeword) <= rslen || len(codeword) > rsN {
		return nil, 0, fmt.Errorf("%w: codeword length %d with parity %d", ErrInvalidDataLen, len(codeword), rslen)
	}

	padded := make([]int, rsN) // polynomial form
	off := rsN - len(codeword)
	for i, b := range codeword {
		padded[off+i] = int(b)
	}

	ncorr, ok := c.decodeMother(padded)
	data := make([]byte, len(codeword)-rslen)
	if !ok {
		copy(data, codeword[:len(data)])
		return data, 0, ErrTooManyErrors
	}
	for i := 0; i < len(data); i++ {
		data[i] = byte(padded[off+i])
	}
	// Count corrections only in the transmitted (unpadded) region.
	corr := 0
	for i := 0; i < len(codeword); i++ {
		if byte(padded[off+i]) != codeword[i] {
			corr++
		}
	}
	_ = ncorr
	// Leading padding must remain zero; otherwise the correction is invalid.
	for i := 0; i < off; i++ {
		if padded[i] != 0 {
			copy(data, codeword[:len(data)])
			return data, 0, ErrTooManyErrors
		}
	}
	return data, corr, nil
}

func (c *rsCodec) decodeMother(recd []int) (int, bool) {
	// Convert to index form for syndrome generation, keeping -1 for zero.
	idx := make([]int, rsN)
	for i := 0; i < rsN; i++ {
		if recd[i] == 0 {
			idx[i] = -1
		} else {
			idx[i] = int(gfLog[recd[i]])
		}
	}

	s := make([]int, c.rslen+1) // index form, s[0] unused
	synError := false
	for i := 1; i <= c.rslen; i++ {
		sum := 0
		for j := 0; j < rsN; j++ {
			if idx[j] != -1 {
				sum ^= int(gfExp[(idx[j]+i*j)%255])
			}
		}
		if sum != 0 {
			synError = true
			s[i] = int(gfLog[sum])
		} else {
			s[i] = -1
		}
	}
	if !synError {
		return 0, true
	}

	elp, l, ok := c.berlekamp(s)
	if !ok {
		return 0, false
	}
	deg := l
	if deg == 0 {
		return 0, false
	}

	// Convert elp to index form and find roots.
	elpIdx := make([]int, deg+1)
	for i := 0; i <= deg; i++ {
		if elp[i] == 0 {
			elpIdx[i] = -1
		} else {
			elpIdx[i] = int(gfLog[elp[i]])
		}
	}
	reg := make([]int, deg+1)
	copy(reg, elpIdx)
	var roots, locs []int
	for i := 1; i <= rsN; i++ {
		q := 1
		for j := 1; j <= deg; j++ {
			if reg[j] != -1 {
				reg[j] = (reg[j] + j) % 255
				q ^= int(gfExp[reg[j]])
			}
		}
		if q == 0 {
			roots = append(roots, i)
			locs = append(locs, rsN-i)
		}
	}
	if len(roots) != deg {
		return 0, false
	}

	// Error evaluator z(x) from syndromes and elp (index form).
	z := make([]int, deg+1) // index form
	for i := 1; i <= deg; i++ {
		sum := 0
		if s[i] != -1 {
			sum ^= int(gfExp[s[i]])
		}
		if elpIdx[i] != -1 {
			sum ^= int(gfExp[elpIdx[i]])
		}
		for j := 1; j < i; j++ {
			if s[j] != -1 && elpIdx[i-j] != -1 {
				sum ^= int(gfExp[(elpIdx[i-j]+s[j])%255])
			}
		}
		if sum == 0 {
			z[i] = -1
		} else {
			z[i] = int(gfLog[sum])
		}
	}

	corr := 0
	for i := 0; i < deg; i++ {
		errVal := 1
		for j := 1; j <= deg; j++ {
			if z[j] != -1 {
				errVal ^= int(gfExp[(z[j]+j*roots[i])%255])
			}
		}
		if errVal == 0 {
			continue
		}
		errIdx := int(gfLog[errVal])
		q := 0
		for j := 0; j < deg; j++ {
			if j != i {
				q += int(gfLog[1^int(gfExp[(locs[j]+roots[i])%255])])
			}
		}
		q %= 255
		mag := int(gfExp[(errIdx-q+255)%255])
		recd[locs[i]] ^= mag
		corr++
	}

	// Recompute syndromes to confirm.
	for i := 1; i <= c.rslen; i++ {
		sum := 0
		for j := 0; j < rsN; j++ {
			if recd[j] != 0 {
				sum ^= int(gfMul(byte(recd[j]), gfExp[(i*j)%255]))
			}
		}
		if sum != 0 {
			return 0, false
		}
	}
	return corr, true
}

func (c *rsCodec) berlekamp(s []int) ([]int, int, bool) {
	rslen := c.rslen
	elp := make([][]int, rslen+2)
	for i := range elp {
		elp[i] = make([]int, rslen)
	}
	d := make([]int, rslen+2)
	l := make([]int, rslen+2)
	ulu := make([]int, rslen+2)

	d[0] = 0
	d[1] = s[1]
	elp[0][0] = 0
	elp[1][0] = 1
	for i := 1; i < rslen; i++ {
		elp[0][i] = -1
		elp[1][i] = 0
	}
	l[0] = 0
	l[1] = 0
	ulu[0] = -1
	ulu[1] = 0
	u := 0

	for {
		u++
		if d[u] == -1 {
			l[u+1] = l[u]
			for i := 0; i <= l[u]; i++ {
				elp[u+1][i] = elp[u][i]
				if elp[u][i] == 0 {
					elp[u][i] = -1
				} else {
					elp[u][i] = int(gfLog[elp[u][i]])
				}
			}
		} else {
			q := u - 1
			for d[q] == -1 && q > 0 {
				q--
			}
			if q > 0 {
				j := q
				for {
					j--
					if d[j] != -1 && ulu[q] < ulu[j] {
						q = j
					}
					if j == 0 {
						break
					}
				}
			}
			if l[u] > l[q]+u-q {
				l[u+1] = l[u]
			} else {
				l[u+1] = l[q] + u - q
			}
			for i := 0; i < rslen; i++ {
				elp[u+1][i] = 0
			}
			for i := 0; i <= l[q]; i++ {
				if elp[q][i] != -1 {
					elp[u+1][i+u-q] = int(gfExp[(d[u]+255-d[q]+elp[q][i])%255])
				}
			}
			for i := 0; i <= l[u]; i++ {
				elp[u+1][i] ^= elp[u][i]
				if elp[u][i] == 0 {
					elp[u][i] = -1
				} else {
					elp[u][i] = int(gfLog[elp[u][i]])
				}
			}
		}
		ulu[u+1] = u - l[u+1]
		if u < rslen {
			if s[u+1] != -1 {
				d[u+1] = int(gfExp[s[u+1]])
			} else {
				d[u+1] = 0
			}
			for i := 1; i <= l[u+1]; i++ {
				if s[u+1-i] != -1 && elp[u+1][i] != 0 {
					d[u+1] ^= int(gfExp[(s[u+1-i]+int(gfLog[elp[u+1][i]]))%255])
				}
			}
			if d[u+1] == 0 {
				d[u+1] = -1
			} else {
				d[u+1] = int(gfLog[d[u+1]])
			}
		}
		if !(u < rslen && l[u+1] <= rslen/2) {
			break
		}
	}
	u++
	if l[u] > rslen/2 {
		return nil, 0, false
	}
	out := make([]int, l[u]+1)
	copy(out, elp[u][:l[u]+1])
	return out, l[u], true
}
