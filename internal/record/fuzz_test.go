package record_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/devfe00/test-banco/internal/record"
)

// fuzzSeedRecord codifica um registro válido (put ou delete) para servir de
// semente do corpus: o fuzzer começa de entradas reais e as vai mutando.
func fuzzSeedRecord(f *testing.F, isDelete bool, key, value string) []byte {
	f.Helper()
	rec := record.Record{Type: record.TypePut, Key: []byte(key), Value: []byte(value)}
	if isDelete {
		rec.Type = record.TypeDelete
		rec.Value = nil
	}
	buf, err := record.Encode(rec)
	if err != nil {
		f.Fatalf("semente inválida: %v", err)
	}
	return buf
}

// FuzzDecode alimenta o Decode com bytes quaisquer e confere o contrato do
// formato: nunca entra em pânico; só devolve ErrTruncated, ErrCorrupt ou io.EOF
// (este só com entrada vazia); e, quando decodifica com sucesso, o registro é
// válido e codificá-lo de novo reproduz exatamente os mesmos bytes.
func FuzzDecode(f *testing.F) {
	put := fuzzSeedRecord(f, false, "chave", "valor")
	del := fuzzSeedRecord(f, true, "chave", "")

	f.Add([]byte{})
	f.Add(put)
	f.Add(del)
	f.Add(put[:len(put)/2])                         // truncado no meio
	f.Add(append(append([]byte{}, put...), del...)) // dois registros seguidos
	flipped := append([]byte{}, put...)
	flipped[len(flipped)-1] ^= 0xFF // último byte do valor alterado: CRC não confere
	f.Add(flipped)
	f.Add(bytes.Repeat([]byte{0xFF}, 32)) // lixo

	f.Fuzz(func(t *testing.T, data []byte) {
		rec, n, err := record.Decode(bytes.NewReader(data))
		if err != nil {
			switch {
			case errors.Is(err, record.ErrTruncated), errors.Is(err, record.ErrCorrupt):
				// erros esperados para entrada incompleta ou inválida
			case errors.Is(err, io.EOF):
				if len(data) != 0 {
					t.Fatalf("io.EOF com %d bytes de entrada; só é válido com entrada vazia", len(data))
				}
			default:
				t.Fatalf("erro fora do contrato: %v", err)
			}
			return
		}

		if n <= 0 || n > len(data) {
			t.Fatalf("n = %d fora do intervalo (0, %d]", n, len(data))
		}
		if rec.Type != record.TypePut && rec.Type != record.TypeDelete {
			t.Fatalf("tipo inválido aceito: %v", rec.Type)
		}
		if len(rec.Key) < 1 || len(rec.Key) > record.MaxKeySize {
			t.Fatalf("tamanho de chave inválido aceito: %d", len(rec.Key))
		}
		if len(rec.Value) > record.MaxValueSize {
			t.Fatalf("tamanho de valor inválido aceito: %d", len(rec.Value))
		}
		if rec.Type == record.TypeDelete && len(rec.Value) != 0 {
			t.Fatalf("delete com valor aceito: %d bytes", len(rec.Value))
		}

		// O formato é canônico: decodificar e codificar de novo dá os mesmos bytes.
		again, err := record.Encode(rec)
		if err != nil {
			t.Fatalf("Encode de um registro decodificado falhou: %v", err)
		}
		if !bytes.Equal(again, data[:n]) {
			t.Fatalf("recodificação difere dos bytes originais:\n original: %x\n recodif.: %x", data[:n], again)
		}
	})
}

// FuzzEncodeDecodeRoundTrip gera registros válidos e confere: (1) ida e volta
// devolve o mesmo registro e consome todos os bytes; (2) dois registros
// seguidos num fluxo saem um de cada vez; (3) cortar em qualquer posição dá
// io.EOF (corte em 0) ou ErrTruncated; (4) inverter qualquer bit sempre dá erro,
// nunca um registro "válido" diferente do original.
func FuzzEncodeDecodeRoundTrip(f *testing.F) {
	f.Add(false, []byte("chave"), []byte("valor"), uint(3), uint(7))
	f.Add(true, []byte("k"), []byte(nil), uint(0), uint(0))
	f.Add(false, []byte{0, 1, 2}, []byte{}, uint(100), uint(100))

	f.Fuzz(func(t *testing.T, isDelete bool, key, value []byte, cut, bit uint) {
		if len(key) == 0 || len(key) > record.MaxKeySize || len(value) > record.MaxValueSize {
			t.Skip("fora dos limites do formato; coberto pelos testes de ErrTooLarge")
		}

		rec := record.Record{Type: record.TypePut, Key: key, Value: value}
		if isDelete {
			rec.Type = record.TypeDelete
			rec.Value = nil
		}

		buf, err := record.Encode(rec)
		if err != nil {
			t.Fatalf("Encode de registro válido falhou: %v", err)
		}

		// 1. Ida e volta.
		got, n, err := record.Decode(bytes.NewReader(buf))
		if err != nil {
			t.Fatalf("Decode de registro recém-codificado falhou: %v", err)
		}
		if n != len(buf) {
			t.Fatalf("n = %d; quer %d", n, len(buf))
		}
		if got.Type != rec.Type || !bytes.Equal(got.Key, rec.Key) || !bytes.Equal(got.Value, rec.Value) {
			t.Fatalf("registro diferente na volta: %+v; quer %+v", got, rec)
		}

		// 2. Dois registros seguidos: cada Decode consome só o seu.
		stream := bytes.NewReader(append(append([]byte{}, buf...), buf...))
		for i := 0; i < 2; i++ {
			_, m, err := record.Decode(stream)
			if err != nil || m != len(buf) {
				t.Fatalf("registro %d do fluxo: n = %d, err = %v", i, m, err)
			}
		}
		if _, _, err := record.Decode(stream); !errors.Is(err, io.EOF) {
			t.Fatalf("depois do último registro: err = %v; quer io.EOF", err)
		}

		// 3. Truncamento em qualquer posição.
		pos := int(cut % uint(len(buf)))
		_, _, err = record.Decode(bytes.NewReader(buf[:pos]))
		if pos == 0 {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("corte em 0: err = %v; quer io.EOF", err)
			}
		} else if !errors.Is(err, record.ErrTruncated) {
			t.Fatalf("corte em %d de %d: err = %v; quer ErrTruncated", pos, len(buf), err)
		}

		// 4. Inverter um bit qualquer nunca pode passar despercebido.
		idx := bit % uint(len(buf)*8)
		corrupted := append([]byte{}, buf...)
		corrupted[idx/8] ^= byte(1) << (idx % 8)
		if _, _, err := record.Decode(bytes.NewReader(corrupted)); err == nil {
			t.Fatalf("bit %d invertido e o Decode aceitou o registro", idx)
		}
	})
}
