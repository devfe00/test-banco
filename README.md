# kvdb

Banco de dados chave-valor persistente, escrito do zero em Go, construído em dupla com ajuda de IA, e testado em produção por uma aplicação nossa.

## O que é

Um banco chave-valor em disco (modelo log append-only com índice em memória, estilo Bitcask), exposto por uma API HTTP. Sem usar BoltDB, Badger ou similares: o motor de armazenamento é nosso.

## Objetivos

- Ter um banco que guarda dado de verdade, sobrevive a crash e roda em produção.
- Provar isso com uma aplicação real nossa, não com um benchmark.

## Objetivos de aprendizagem

- Persistência em disco, formato de arquivo, checksums e `fsync`.
- Log append-only, índice, recuperação após crash e compactação.
- Concorrência (um escritor, vários leitores) e testes de falha.
- Diferenças entre Windows, macOS e Linux em arquivos.
- Servir um banco pela rede e operá-lo em produção.
- Trabalhar com IA de forma disciplinada: design primeiro, testes junto, revisão de tudo.

## Linguagens e ferramentas

- **Go** (banco, servidor, cliente), com `go test`, `-race` e fuzzing.
- **TypeScript** (aplicação na Vercel).
- **GitHub Actions** (CI em Windows, macOS e Linux) e **Docker** (deploy do servidor).
- Depois: reescrita em **Rust** por um de nós, usando o formato e os testes daqui como especificação.

## Onde roda

- **Aplicação de teste:** Vercel (front + rotas de API).
- **Banco (`kvdbd`):** host com disco persistente (Fly.io, Railway ou VPS), uma instância só. A Vercel não consegue hospedar o banco (sem disco persistente). Ver `docs/DESIGN.md`, seções 2 e 9.

## Aplicação de teste (proposta)

Encurtador de links: `POST` cria um código curto → grava `link:<código>` = URL no kvdb; `GET /<código>` lê e redireciona. É pura chave-valor, tem leitura pesada e escrita leve, e dá para ver funcionando no dia a dia. Repositório separado.

## Estrutura

```
cmd/kvdbd/              binário do servidor
internal/record/        formato binário do registro (+ testes)
internal/engine/        motor em disco (esqueleto)
internal/store/         interface Store (o contrato)
  memstore/             banco em memória
  storetest/            suíte de testes de contrato
internal/server/        HTTP (esqueleto)
docs/DESIGN.md          design completo
.github/workflows/      CI
Dockerfile
```

## Como rodar

```
go test ./...
go test ./... -race     # macOS e Linux
```

## Divisão do trabalho

- **Dev A** — engine: `internal/engine` (+ `internal/record`). Marcos M1 a M4 da coluna A.
- **Dev B** — `internal/server`, `cmd/kvdbd`, Dockerfile e deploy, app na Vercel, e rodar/testar tudo no Windows.
- **Os dois** — revisar o design, revisar os PRs um do outro, testes de crash e fuzz.

O contrato entre os dois é `internal/store.Store` + a suíte `storetest`. Dev B desenvolve contra `memstore` enquanto Dev A constrói o engine; no marco M3 se encontram.

Marcos detalhados: `docs/DESIGN.md`, seção 13.

## Regras de trabalho com IA

1. Todo trabalho começa lendo/atualizando `docs/DESIGN.md`. Passe-o como contexto em toda conversa com a IA.
2. Um módulo por vez, PRs pequenos.
3. Teste junto com o código (principalmente teste de falha); peça o teste antes da implementação.
4. Nenhum merge com CI vermelho em qualquer um dos três sistemas.
5. Leia o diff inteiro antes de aprovar; código que a IA escreveu e ninguém entendeu não entra.
6. Mudou o formato em disco? Primeiro o `DESIGN.md`, depois o código.
