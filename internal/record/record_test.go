package record

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	cases := []Record{
		{Type: TypePut, Key: []byte("chave"), Value: []byte("valor")},
		{Type: TypePut, Key: []byte("k"), Value: nil}, // valor vazio é válido
		{Type: TypeDelete, Key: []byte("morta")},
		{Type: TypePut, Key: []byte("bin"), Value: []byte{0, 1, 2, 255, 254}},
	}
	for _, want := range cases {
		enc, err := Encode(want)
		if err != nil {
			t.Fatal(err)
		}
		if len(enc) != want.EncodedSize() {
			t.Fatalf("tamanho %d != EncodedSize %d", len(enc), want.EncodedSize())
		}
		got, n, err := Decode(bytes.NewReader(enc))
		if err != nil || n != len(enc) {
			t.Fatalf("Decode: n=%d err=%v", n, err)
		}
		if got.Type != want.Type || !bytes.Equal(got.Key, want.Key) || !bytes.Equal(got.Value, want.Value) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
}

func TestEncodeInvalid(t *testing.T) {
	big := make([]byte, MaxKeySize+1)
	bigVal := make([]byte, MaxValueSize+1)
	cases := []struct {
		name string
		rec  Record
		want error
	}{
		{"chave vazia", Record{Type: TypePut, Key: nil}, ErrInvalid},
		{"tipo zero", Record{Type: 0, Key: []byte("k")}, ErrInvalid},
		{"delete com valor", Record{Type: TypeDelete, Key: []byte("k"), Value: []byte("v")}, ErrInvalid},
		{"chave grande", Record{Type: TypePut, Key: big}, ErrTooLarge},
		{"valor grande", Record{Type: TypePut, Key: []byte("k"), Value: bigVal}, ErrTooLarge},
	}
	for _, c := range cases {
		if _, err := Encode(c.rec); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, quer %v", c.name, err, c.want)
		}
	}
}

func TestSequence(t *testing.T) {
	var buf bytes.Buffer
	recs := []Record{
		{Type: TypePut, Key: []byte("a"), Value: []byte("1")},
		{Type: TypeDelete, Key: []byte("a")},
		{Type: TypePut, Key: []byte("b"), Value: []byte("2")},
	}
	total := 0
	for _, r := range recs {
		enc, _ := Encode(r)
		total += len(enc)
		buf.Write(enc)
	}
	rd := bytes.NewReader(buf.Bytes())
	consumed := 0
	for i, want := range recs {
		got, n, err := Decode(rd)
		if err != nil {
			t.Fatalf("registro %d: %v", i, err)
		}
		consumed += n
		if got.Type != want.Type || !bytes.Equal(got.Key, want.Key) {
			t.Fatalf("registro %d: got %+v", i, got)
		}
	}
	if consumed != total {
		t.Fatalf("consumiu %d de %d bytes", consumed, total)
	}
	if _, _, err := Decode(rd); err != io.EOF {
		t.Fatalf("depois do último, err = %v; quer io.EOF", err)
	}
}

// Simula crash: o arquivo foi cortado em qualquer ponto do registro.
func TestTruncatedAtEveryByte(t *testing.T) {
	enc, _ := Encode(Record{Type: TypePut, Key: []byte("chave"), Value: []byte("valor")})
	for cut := 0; cut < len(enc); cut++ {
		_, n, err := Decode(bytes.NewReader(enc[:cut]))
		switch {
		case cut == 0 && err != io.EOF:
			t.Fatalf("corte 0: err = %v; quer io.EOF", err)
		case cut > 0 && !errors.Is(err, ErrTruncated):
			t.Fatalf("corte %d: err = %v; quer ErrTruncated", cut, err)
		}
		if n > cut {
			t.Fatalf("corte %d: consumiu %d bytes", cut, n)
		}
	}
}

// Simula bit rot: qualquer bit trocado precisa ser detectado, nunca aceito.
func TestBitFlipAlwaysDetected(t *testing.T) {
	enc, _ := Encode(Record{Type: TypePut, Key: []byte("chave"), Value: []byte("valor")})
	for i := range enc {
		for bit := 0; bit < 8; bit++ {
			bad := append([]byte(nil), enc...)
			bad[i] ^= 1 << bit
			_, _, err := Decode(bytes.NewReader(bad))
			if !errors.Is(err, ErrCorrupt) && !errors.Is(err, ErrTruncated) {
				t.Fatalf("byte %d bit %d: err = %v; quer ErrCorrupt ou ErrTruncated", i, bit, err)
			}
		}
	}
}
