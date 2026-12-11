// Package record define o formato binário de um registro no log em disco.
// A especificação oficial está em docs/DESIGN.md (seção 3). Se mudar aqui,
// mude lá, e vice-versa.
//
// Layout (little-endian):
//
//	| crc32c (4) | tipo (1) | tamanho_chave (4) | tamanho_valor (4) | chave | valor |
//
// O CRC32C cobre tudo depois dos 4 primeiros bytes (tipo até o fim do valor).
package record

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

type Type uint8

const (
	TypePut    Type = 1
	TypeDelete Type = 2 // tombstone: valor sempre vazio
)

const (
	HeaderSize   = 13
	MaxKeySize   = 1 << 16  // 64 KiB
	MaxValueSize = 16 << 20 // 16 MiB
)

var (
	// ErrInvalid: o Record em memória não pode ser codificado.
	ErrInvalid = errors.New("record: tipo inválido, chave vazia ou delete com valor")
	// ErrTooLarge: chave ou valor acima dos limites.
	ErrTooLarge = errors.New("record: chave ou valor acima do limite")
	// ErrCorrupt: os bytes lidos não formam um registro válido (CRC ou campos).
	ErrCorrupt = errors.New("record: registro corrompido")
	// ErrTruncated: o arquivo terminou no meio do registro (típico de crash).
	ErrTruncated = errors.New("record: registro incompleto")
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

type Record struct {
	Type  Type
	Key   []byte
	Value []byte
}

// EncodedSize é o tamanho em bytes do registro já codificado.
func (r Record) EncodedSize() int { return HeaderSize + len(r.Key) + len(r.Value) }

// Encode serializa o registro.
func Encode(r Record) ([]byte, error) {
	if r.Type != TypePut && r.Type != TypeDelete {
		return nil, ErrInvalid
	}
	if len(r.Key) == 0 || (r.Type == TypeDelete && len(r.Value) != 0) {
		return nil, ErrInvalid
	}
	if len(r.Key) > MaxKeySize || len(r.Value) > MaxValueSize {
		return nil, ErrTooLarge
	}
	buf := make([]byte, r.EncodedSize())
	buf[4] = byte(r.Type)
	binary.LittleEndian.PutUint32(buf[5:9], uint32(len(r.Key)))
	binary.LittleEndian.PutUint32(buf[9:13], uint32(len(r.Value)))
	copy(buf[HeaderSize:], r.Key)
	copy(buf[HeaderSize+len(r.Key):], r.Value)
	binary.LittleEndian.PutUint32(buf[0:4], crc32.Checksum(buf[4:], castagnoli))
	return buf, nil
}

// Decode lê UM registro de rd e devolve também quantos bytes consumiu.
//
//   - io.EOF: não havia nenhum byte (fim limpo do arquivo).
//   - ErrTruncated: o arquivo acabou no meio do registro.
//   - ErrCorrupt: o registro está inteiro mas inválido (CRC ou campos).
func Decode(rd io.Reader) (Record, int, error) {
	var hdr [HeaderSize]byte
	n, err := io.ReadFull(rd, hdr[:])
	if err != nil {
		if err == io.EOF {
			return Record{}, 0, io.EOF
		}
		if err == io.ErrUnexpectedEOF {
			return Record{}, n, ErrTruncated
		}
		return Record{}, n, err
	}

	t := Type(hdr[4])
	keyLen := binary.LittleEndian.Uint32(hdr[5:9])
	valLen := binary.LittleEndian.Uint32(hdr[9:13])
	if (t != TypePut && t != TypeDelete) ||
		keyLen == 0 || keyLen > MaxKeySize || valLen > MaxValueSize ||
		(t == TypeDelete && valLen != 0) {
		return Record{}, n, ErrCorrupt
	}

	body := make([]byte, int(keyLen)+int(valLen))
	m, err := io.ReadFull(rd, body)
	n += m
	if err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return Record{}, n, ErrTruncated
		}
		return Record{}, n, err
	}

	h := crc32.New(castagnoli)
	h.Write(hdr[4:])
	h.Write(body)
	if h.Sum32() != binary.LittleEndian.Uint32(hdr[0:4]) {
		return Record{}, n, ErrCorrupt
	}
	return Record{Type: t, Key: body[:keyLen:keyLen], Value: body[keyLen:]}, n, nil
}
