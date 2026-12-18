//go:build windows

package engine

import "os"

// syncDir existe só para manter a mesma assinatura da versão Unix: no Windows não
// há fsync de diretório, então aqui apenas se confere que o diretório existe.
func syncDir(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	return nil
}
