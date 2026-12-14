# Dudu

Assistente pessoal no Telegram, feito em Go. Por enquanto ele faz uma coisa: gera convites de cadastro para o app de casamentos, com confirmação por botão.

- Fala com o Telegram por **long polling**: não precisa de domínio, porta aberta nem certificado.
- Responde **só ao seu user id** do Telegram, e só em chat privado. Qualquer outra pessoa é ignorada e registrada no log.
- Guarda o estado num arquivo **SQLite** (`modernc.org/sqlite`, sem CGO).

## Comandos

| Comando | O que faz |
| --- | --- |
| `/convite Nome` | Pergunta "Gerar convite para Nome, válido por 7 dias?" com os botões **✅ Gerar** e **❌ Cancelar**. Ao confirmar, chama o app e devolve o link para encaminhar. |
| `/convite Nome 72h` ou `/convite Nome 3d` | Mesma coisa, com outra validade (de 1 h a 30 dias). |
| `/convites` | Lista os 10 últimos convites gerados. |
| `/ajuda` | Mostra os comandos. |

Detalhes do fluxo de convite:

- O botão vale por 15 minutos e só pode ser usado uma vez; tocar de novo não gera um segundo convite.
- Se o app não responder (erro de rede ou 5xx), aparece **🔁 Tentar de novo**.
- Se o app devolver 401, o Dudu avisa que o `INVITE_API_TOKEN` não bate; se devolver 400, mostra o motivo.

## Como ele fala com o app de casamentos

```
POST {INVITE_API_URL}/internal/invites
Authorization: Bearer {INVITE_API_TOKEN}
Content-Type: application/json

{"note": "Ana e João", "expires_in_hours": 72}   # expires_in_hours é omitido para usar o padrão (168 h)
```

Resposta `201`: `{"id": "...", "url": "https://.../register?invite=...", "expires_at": "2026-12-17T20:53:36Z"}`.

O nome vai como `note`. O Dudu não registra no log nem o nome nem o link: só o `id` e a validade.

## Configuração

Copie `.env.example` para `.env` e preencha:

| Variável | Obrigatória | Descrição |
| --- | --- | --- |
| `TELEGRAM_BOT_TOKEN` | sim | Token do bot, dado pelo @BotFather. |
| `TELEGRAM_ALLOWED_USER_ID` | sim | Seu user id numérico do Telegram (o @userinfobot mostra). |
| `INVITE_API_TOKEN` | sim | O mesmo `INVITE_API_TOKEN` do serviço `api` do app de casamentos. |
| `INVITE_API_URL` | não | Padrão `http://api:8081` (nome do serviço na rede do compose). |
| `INVITE_API_TIMEOUT` | não | Tempo máximo de cada chamada. Padrão `10s`. |
| `DB_PATH` | não | Arquivo SQLite. Padrão `dudu.db`; no container, `/data/dudu.db`. |

Se faltar alguma variável obrigatória, o Dudu não sobe e diz qual é.

**Cuidado com o `INVITE_API_TOKEN`:** quem tem esse token cria convites e, portanto, contas no app. Ele deve existir só no `.env` do `api` e no do Dudu, nunca no repositório.

## Deploy na VM (Docker Compose)

O Dudu roda como mais um container na **mesma rede do compose** do app de casamentos e chama `http://api:8081`. Assim a porta 8081 nunca sai do Docker.

1. Clone este repositório na VM, ao lado do app de casamentos, e crie o `.env`:

   ```bash
   git clone https://github.com/eduardoluiz7/dudu.git
   cd dudu && cp .env.example .env && chmod 600 .env && nano .env
   ```

2. No `docker-compose.yml` do app, confira o serviço `api`:

   ```yaml
   environment:
     INVITE_API_TOKEN: ${INVITE_API_TOKEN}
     INTERNAL_API_ADDR: 0.0.0.0:8081
   # sem "ports" para a 8081
   ```

3. Acrescente o serviço `dudu`, como em [`deploy/compose.example.yml`](deploy/compose.example.yml), e suba:

   ```bash
   docker compose up -d --build dudu
   docker compose logs -f dudu
   ```

4. Mande `/convite Teste 1h` para o bot e confirme. O link deve chegar em segundos.

A imagem é `distroless` (cerca de 23 MB, sem shell e sem `curl`), roda como usuário sem privilégios e guarda o banco no volume `dudu-data`.

### Testar o endpoint a partir da VM

Como a 8081 não é publicada, um `curl` no shell da VM não chega nela, e a imagem do Dudu não tem `curl`. Use um container descartável na mesma rede (descubra o nome dela com `docker network ls`; costuma ser `<pasta-do-compose>_default`). **Isso cria um convite de verdade:**

```bash
docker run --rm --network <rede-do-compose> curlimages/curl -sS -X POST http://api:8081/internal/invites \
  -H "Authorization: Bearer $INVITE_API_TOKEN" -H "Content-Type: application/json" \
  -d '{"note":"teste","expires_in_hours":1}'
```

### Backup

O estado inteiro é o arquivo `/data/dudu.db` no volume. Para copiar:

```bash
docker compose cp dudu:/data/dudu.db ./dudu-$(date +%F).db
```

Um `cron` diário levando essa cópia para o Object Storage da Magalu Cloud já resolve.

## Desenvolvimento

Requer Go 1.26.

```bash
go test ./...
```

Os testes usam um servidor HTTP falso no lugar do app de casamentos, então não precisam dele nem do Telegram.

Para rodar fora do Docker, contra o app rodando local, publique a porta interna só em loopback no compose do app (`127.0.0.1:8081:8081`) e aponte o Dudu para ela:

```bash
set -a; . ./.env; set +a
INVITE_API_URL=http://127.0.0.1:8081 DB_PATH=./dudu.db go run ./cmd/dudu
```

Use um bot de teste no @BotFather para não disputar as mensagens com o Dudu da VM: o Telegram entrega cada mensagem a um só processo em long polling.

### Estrutura

```
cmd/dudu/              ponto de entrada
internal/config/       leitura das variáveis de ambiente
internal/invites/      cliente do endpoint de convites
internal/store/        SQLite: pedidos pendentes e histórico de convites
internal/assistant/    lógica dos comandos, sem depender do Telegram
internal/telegram/     adaptador do Telegram (long polling, whitelist, botões)
deploy/                exemplo de compose
```

Para um comando novo: trate-o em `internal/assistant` (que devolve texto e botões) e acrescente-o em `Commands()`. O adaptador do Telegram não precisa mudar.

## Próximas fases

Do plano: salvar links para ver/ler depois (`/lista`, `/sorteia`, `/feito`), `/stats` do app e `/status` da VM; depois linguagem natural com Claude Haiku e lembretes.
