# kvdb — Documento de design (v0.1)

Status: rascunho para revisão dos dois. Qualquer mudança no formato em disco (seção 3) exige atualizar este documento **antes** do código.

## 1. Objetivo e não-objetivos

**Objetivo:** um banco de dados chave-valor persistente, escrito do zero em Go, acessível por HTTP, que roda em produção servindo uma aplicação nossa de verdade.

**Garantias do v1**

- Se `Put`/`Delete` retornou sucesso (com `SyncAlways`), o dado sobrevive a queda de energia ou crash do processo.
- Depois de um crash, o banco reabre sozinho e fica consistente: cada operação ou foi aplicada por inteiro, ou não foi.
- Corrupção em disco é **detectada** (checksum), nunca devolvida como dado válido.
- Seguro para uso concorrente dentro de um processo.

**Não-objetivos do v1:** SQL, transações com várias chaves, replicação, cluster, mais de um processo no mesmo diretório, varredura por intervalo de chaves, criptografia em disco.

**Limites conhecidos (Bitcask):** todas as chaves precisam caber na RAM; os valores ficam no disco.

## 2. Arquitetura

```
Navegador → App na Vercel (front + rotas de API) → HTTPS + Bearer token → kvdbd → engine → arquivos .seg
                                                     (host com disco persistente)
```

**Importante:** a Vercel roda funções serverless sem disco persistente e sem processo de longa duração. O **banco não pode rodar nela**. A aplicação roda na Vercel; o `kvdbd` roda em um host com volume persistente (Fly.io, Railway, ou um VPS pequeno). Detalhes e regra de uma instância só na seção 9.

Pacotes:

| Pacote | O que faz | Dono |
|---|---|---|
| `internal/record` | formato binário de um registro (encode/decode + CRC) | A |
| `internal/engine` | segmentos, índice, Put/Get/Delete, recuperação, compactação | A |
| `internal/store` | interface `Store` (o contrato) + `ErrNotFound` e `ErrAlreadyExists` | ambos |
| `internal/store/memstore` | implementação em memória (referência + desenvolvimento do servidor) | B |
| `internal/store/storetest` | suíte de testes de contrato, roda contra qualquer `Store` | ambos |
| `internal/server` | HTTP, autenticação, limites | B |
| `cmd/kvdbd` | binário do servidor | B |

## 3. Formato do registro

Todos os inteiros em **little-endian**. Um registro:

| Offset | Tamanho | Campo |
|---|---|---|
| 0 | 4 | CRC32C (Castagnoli) de tudo do offset 4 até o fim do valor |
| 4 | 1 | tipo: `1` = put, `2` = delete (tombstone) |
| 5 | 4 | tamanho da chave (`k`), 1 ≤ k ≤ 65536 |
| 9 | 4 | tamanho do valor (`v`), 0 ≤ v ≤ 16 MiB; `0` obrigatório no delete |
| 13 | k | chave |
| 13+k | v | valor |

Implementação de referência: `internal/record`. Regras de leitura:

- Zero bytes lidos → fim limpo do arquivo.
- Arquivo acaba no meio do registro → **truncado** (típico de crash).
- Campos inválidos ou CRC diferente → **corrompido**.

## 4. Layout em disco

```
data/
  LOCK            # impede dois processos no mesmo diretório
  000001.seg      # segmentos imutáveis (somente leitura)
  000002.seg
  000003.seg      # segmento ativo (único que recebe escrita)
```

- Um segmento é uma sequência de registros, sem cabeçalho de arquivo no v1.
- O id é numérico crescente, com 6 dígitos. A **ordem dos ids é a ordem do tempo**: registro mais novo vence.
- O segmento ativo é aberto para escrita; quando `tamanho + registro > MaxSegmentSize` (padrão 64 MiB), faz `fsync`, vira imutável e cria o próximo id.
- Arquivos `*.tmp` encontrados na abertura são lixo de compactação interrompida: apagar.
- Nunca se rotaciona um segmento vazio: um registro maior que `MaxSegmentSize` ganha um segmento só para ele.
- Os ids precisam ser contínuos (sem buraco no meio). Buraco = segmento faltando: o banco recusa abrir (`ErrMissingSegment`). Faltar os mais antigos é normal (a compactação os apaga).
- Arquivos que não seguem o padrão `NNNNNN.seg` são ignorados.
- Chaves e valores só existem dentro dos registros e do índice em memória; nenhuma chave vira nome de arquivo ou caminho (vale também para a compactação).

## 5. Engine

Estruturas:

- **Índice (keydir):** `map[string]entry`, onde `entry = {segmento, offset, tamanho_do_registro}`. Protegido por `sync.RWMutex`.
- **Escritor:** um único writer (mutex). Escreve o registro **inteiro em uma única chamada `Write`**, guarda o offset por conta própria (não usar `O_APPEND` para saber o offset).
- **Leitores:** um `*os.File` somente leitura por segmento, lendo com `ReadAt` (seguro em paralelo).

Operações:

- **Put(k, v):** codifica → escreve no segmento ativo → `fsync` conforme a política → só então atualiza o índice.
- **PutIfAbsent(k, v):** valida tamanhos (mesmas regras do Put, mesmo se a chave já existir) → se a chave está no índice, devolve `ErrAlreadyExists` sem escrever nada → senão grava como o Put. Tudo sob o lock do escritor, então não há corrida entre a checagem e a escrita.
- **Get(k):** índice → `ReadAt(offset, tamanho)` → `Decode` (confere CRC) → devolve cópia do valor. Se o CRC falhar, retorna erro de corrupção, nunca o dado.
- **Delete(k):** se a chave existe, escreve tombstone → `fsync` → remove do índice. Chave inexistente: sucesso sem escrever.

**Política de fsync (`SyncPolicy`):** `SyncAlways` (padrão), `SyncInterval` (a cada N ms), `SyncNever` (só testes). No macOS, `File.Sync()` do Go já usa `F_FULLFSYNC`; usar sempre ele.

## 6. Recuperação na abertura

1. Pegar o `LOCK`. Apagar `*.tmp`.
2. Listar segmentos em ordem de id, conferir que não há buraco no meio, e ler cada um do início ao fim com `Decode`, aplicando put/delete no índice.
3. **Segmento imutável** com `ErrTruncated` ou `ErrCorrupt` → **recusar abrir**, com erro claro (não adivinhar).
4. **Segmento ativo (o último)** com erro → `truncate` do arquivo no offset do primeiro registro inválido, registrar no log quantos bytes foram descartados, e seguir. Isso cobre o caso normal de crash no meio de uma escrita.
5. Abrir o segmento ativo para escrita no fim do arquivo.

Limitação aceita no v1: corrupção no **meio** do segmento ativo descarta também os registros válidos que vêm depois. `Options.Strict` (padrão `false`) faz o `Open` recusar nesse caso, sem alterar o arquivo. Os avisos (bytes descartados) vão para `Options.Logf`, ou `log.Printf` se for nil.

## 7. Compactação (fase 2)

Remove versões antigas e chaves apagadas. Esboço:

1. Escolher todos os segmentos imutáveis.
2. Percorrer em ordem de id e escrever em `NNNNNN.seg.tmp` só os registros que o índice ainda aponta (os vivos), **mantendo os tombstones** no v1.
3. `fsync` do `.tmp`, fechar leitores desses segmentos, renomear o `.tmp` por cima do segmento de maior id compactado, atualizar o índice, apagar os segmentos antigos **em ordem crescente de id**.

Por que a ordem importa: se cair no meio, os arquivos que sobraram, reproduzidos em ordem de id, ainda dão o mesmo estado. Descartar tombstones só será seguro depois de provarmos isso com teste de injeção de falha (cair entre cada passo).

**Windows:** não dá para renomear/apagar arquivo que está aberto. Por isso o passo de "fechar leitores antes" é obrigatório e deve ficar atrás de um lock que bloqueia leituras por um instante.

## 8. API HTTP

Autenticação: header `Authorization: Bearer <KVDB_TOKEN>` em todas as rotas (exceto `/healthz`). Token vem de variável de ambiente.

| Método e rota | Corpo | Resposta |
|---|---|---|
| `PUT /v1/kv/{key...}` | bytes do valor | `204` (grava ou sobrescreve) |
| `PUT /v1/kv/{key...}` com `If-None-Match: *` | bytes do valor | `204` se criou, `412` se a chave já existe (não sobrescreve) |
| `GET /v1/kv/{key...}` | — | `200` + bytes do valor, ou `404` |
| `DELETE /v1/kv/{key...}` | — | `204` (idempotente) |
| `GET /healthz` | — | `200` se saudável, `503` se o engine estiver fechado ou quebrado por falha de disco |

- Chaves binárias vão com percent-encoding na URL. A chave é sempre tratada como bytes opacos: nunca é usada como nome de arquivo ou caminho.
- Segmentos "." e ".." escritos literalmente no caminho (ex.: /v1/kv/a/../b) são normalizados pelo roteador HTTP, que responde com redirect 307 antes de chegar ao handler; nada é gravado. Para usar ".." como chave de verdade, o cliente envia %2e%2e.
- `If-None-Match: *` é o único valor aceito nesse header; qualquer outro valor devolve `400`. O `PutIfAbsent` é atômico: a checagem e a escrita acontecem sob o mesmo lock do escritor, então duas requisições simultâneas para a mesma chave nunca criam as duas (uma recebe `412`). É o que o encurtador usa para não sobrescrever links existentes.
- `/healthz` não exige token. Ele devolve `503` quando o engine sinaliza falha irrecuperável de escrita (`Healthy()`), para o host reiniciar ou alertar.
- Erros: `400` chave vazia/grande ou `If-None-Match` inválido, `401` token ausente/errado, `412` chave já existe (só com `If-None-Match: *`), `413` valor maior que 16 MiB, `500` erro interno (nunca vazar caminhos do disco; o erro real vai só para o log).
- `GET` responde com `Content-Type: application/octet-stream` e `X-Content-Type-Options: nosniff`.
- Timeouts de leitura/escrita e `Shutdown` gracioso (fecha o engine por último).

## 9. Produção

- `kvdbd` roda em container (ver `Dockerfile`) com **um** volume persistente em `/data`.
- **Exatamente uma instância**: sem autoscale e sem deploy com duas versões rodando ao mesmo tempo no mesmo volume (o `LOCK` protege, mas o deploy falharia; configurar "parar a antiga antes de subir a nova").
- HTTPS é terminado pelo host (Fly/Railway/proxy); o app da Vercel chama `https://...` com o token em variável de ambiente do projeto Vercel.
- Backup: copiar o diretório `data/` com o banco parado, ou copiar os segmentos imutáveis (são só leitura). Definir rotina antes de guardar dado que importa.

## 10. Portabilidade Windows / macOS / Linux

- Caminhos sempre com `filepath.Join`.
- Fim de linha: `.gitattributes` força LF.
- `fsync` de diretório (necessário após criar/renomear arquivo em Linux/macOS) não existe no Windows: isolar em `syncdir_unix.go` e `syncdir_windows.go` com build tags.
- Sem `mmap` no v1.
- Lock de diretório: arquivo `LOCK` com `github.com/gofrs/flock` (flock no Unix, LockFileEx no Windows). Uma segunda abertura devolve `ErrLocked`; o lock é liberado no `Close` e quando o processo morre.
- CI roda tudo em Windows, macOS e Linux a cada push.

## 11. Estratégia de testes

1. **Contrato** (`storetest`): mesma suíte para `memstore` e `engine`.
2. **Persistência:** abrir → gravar → fechar → reabrir → conferir.
3. **Crash:** cortar o segmento ativo em *cada* byte de um registro e reabrir; o banco precisa abrir e ter o estado anterior à escrita interrompida.
4. **Corrupção:** inverter um bit em cada posição; o `Get` precisa dar erro, nunca valor errado.
5. **Fuzz** (`go test -fuzz`) no `Decode` e numa sequência aleatória de Put/Get/Delete comparada com um `map` simples (modelo).
6. **Arquivos dourados (golden):** `testdata/*.seg` versionados, que qualquer implementação (inclusive a futura em Rust) deve ler e produzir o mesmo estado.

## 12. Decisões em aberto

- Valor padrão de `SyncPolicy` em produção: proposta de manter `SyncAlways`; `SyncInterval` fica no backlog (hoje devolve `ErrNotImplemented`) e `SyncNever` é só para testes (sem fsync na rotação, um crash pode deixar segmento antigo incompleto).
- Operações atômicas como incremento (necessárias para contador de cliques no app).
- Nome do projeto e do módulo Go (hoje `github.com/devfe00/test-banco`).

## 13. Roadmap

| Marco | Dev A (engine) | Dev B (servidor, deploy, app) |
|---|---|---|
| M0 | formato do registro + contrato + CI (já no esqueleto) | idem |
| M1 | `Put/Get/Delete` em um segmento, passa `storetest` | servidor HTTP com `memstore`, testado com `curl` |
| M2 | reabertura, recuperação, rotação de segmentos, lock de diretório, testes de crash (concluído; faltam fuzz e teste com processo encerrado à força) | deploy do `kvdbd` (ainda com `memstore`) + app na Vercel funcionando contra ele |
| M3 | integrar engine no `kvdbd`; revisão cruzada | produção com volume persistente; testes no Windows |
| M4 | compactação + testes de falha | métricas simples, backup, rate limit |
| M5 | congelar o formato v1 + golden files | documentação de uso e do app |
