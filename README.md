# Dudu

Assistente pessoal no Telegram, feito em Go. Guarda links para ver ou ler depois, manda lembretes, anota coisas soltas, faz um resumo toda manhã, avisa quando um produto baixa de preço, rastreia encomendas e gera convites de cadastro para o Amavio.

- Fala com o Telegram por **long polling**: não precisa de domínio, porta aberta nem certificado.
- Responde **só ao seu user id** do Telegram, e só em chat privado. Qualquer outra pessoa é ignorada e registrada no log.
- Guarda tudo num arquivo **SQLite** (`modernc.org/sqlite`, sem CGO).
- **Conversa com IA grátis (opcional):** com uma chave da Groq, dá para falar normalmente ("me lembra amanhã às 9 de pagar o buffet"). Sem chave, tudo funciona por comandos e não há custo nenhum.
- Títulos vêm do `<title>`/`og:title` da página, e as datas são lidas por regras em português.

## O que ele faz

### 💬 Conversa

Com `GROQ_API_KEY` no `.env`, qualquer mensagem sem link e sem `/` vai para um modelo de IA (Llama 3.3 70B na Groq, plano grátis). A IA só entende o pedido e escolhe qual ação do Dudu usar; quem executa é o próprio Dudu, com as mesmas regras dos comandos. Por isso a resposta de uma ação é a mesma do comando, e o convite continua pedindo confirmação no botão.

- "anota que o buffet pediu o contrato até sexta" vira nota; "me lembra sexta às 18h de buscar o terno" vira lembrete; "o que tem na fila de vídeos?" lista a fila; "marca o 12 como visto" usa o número da lista.
- Pergunta ou papo sem ação recebe uma resposta curta da IA.
- O Dudu lembra das últimas mensagens das últimas 6 horas (guardadas no SQLite por 7 dias). `/esquecer` apaga esse histórico.
- Se a IA não responder (cota grátis estourada, rede), a mensagem vira nota e o Dudu avisa. Com `GEMINI_API_KEY`, o Gemini é tentado antes disso.
- Links continuam indo direto para a fila, sem passar pela IA. Os comandos continuam funcionando igual.

O texto das mensagens sem link vai para a Groq (e para o Google, se o Gemini estiver ligado). A Groq não usa os dados para treinar modelos; o Google, no plano grátis, pode usar.

### 📌 Ver/ler depois

Mande ou encaminhe qualquer mensagem com link. O Dudu guarda o link, busca o título da página e adivinha o tipo pelo site: 🎬 vídeo (YouTube, Vimeo…), 📺 assistir (Netflix, Prime, Globoplay, IMDb…), 🎧 podcast (Spotify, Apple Podcasts) ou 📖 leitura (o resto). Palavras com `#` na mensagem viram tags. Links repetidos não são duplicados.

| Comando | O que faz |
| --- | --- |
| `/lista` | Mostra a fila, com números. Filtre com `/lista video`, `/lista leitura`, `/lista assistir`, `/lista podcast` ou `/lista #viagem`. |
| `/sorteia` | Escolhe algo da fila, com os botões ✅ Feito e 🎲 Outro. Aceita os mesmos filtros. |
| `/feito 12` | Tira o item 12 da fila, como visto ou lido. |
| `/apagar 12` | Apaga o item 12. |

### ⏰ Lembretes

| Comando | Quando dispara |
| --- | --- |
| `/lembrar em 30min tirar o bolo` | daqui a 30 minutos (também: `em 2h`, `daqui a 3 dias`, `2 horas`) |
| `/lembrar 18h ligar pro buffet` | hoje às 18h, ou amanhã se já passou |
| `/lembrar amanhã 9h pagar o buffet` | `hoje`, `amanhã`, `depois de amanhã` |
| `/lembrar sexta 10h prova do terno` | próximo dia da semana (`seg`, `terça`, `na quinta às 8h`…) |
| `/lembrar 20/12 14:30 cartório` | data, com ano opcional (`20/12/2027`) |

Sem horário, vale 9h. Na hora marcada chega "⏰ texto" com os botões **+15 min**, **+1 h** e **Amanhã 9h**. Use `/lembretes` para ver os próximos e `/cancelar 3` para cancelar.

### 📝 Notas

Sem IA, qualquer texto sem link que você mandar vira nota, com o botão 🗑 Desfazer. Com IA, peça "anota ..." ou use `/nota texto`. Depois, `/notas` mostra as últimas, `/notas florista` busca e `/apagarnota 5` apaga.

### ☀️ Resumo diário

Todo dia às 8h (configurável) chegam os lembretes do dia, o tamanho da fila e uma sugestão sorteada da fila. Se não houver nada, ele não manda.

### 💰 Alerta de preço

| Comando | O que faz |
| --- | --- |
| `/monitorar LINK 300` | Guarda o produto e avisa quando ele ficar em R$ 300 ou menos. Aceita `299,90`, `R$ 1.299,90` etc. |
| `/monitorar LINK` | Sem alvo: avisa sempre que o preço chegar no menor valor já visto. |
| `/precos` | Produtos monitorados, com preço atual, alvo e menor preço visto. |
| `/desmonitorar 2` | Para de monitorar o produto 2 (também tem o botão 🛑 nas mensagens). |

- O preço vem da própria página do produto, sem API paga: primeiro dos dados estruturados (JSON-LD `Product`/`Offer`, que Mercado Livre, Magalu, Kabum e a maioria das lojas publicam), depois das metatags de preço e, na Amazon, do preço visível.
- Sites que pedem captcha ou recusam robôs (a Amazon às vezes faz isso) não dão para monitorar; o Dudu avisa na hora.
- Abaixo do alvo, ele avisa uma vez, e de novo só se baixar mais ou se subir acima do alvo e cair outra vez.
- Se a leitura falhar 4 vezes seguidas (anúncio encerrado, página mudou), chega um aviso com o botão para parar.

### 📦 Rastreio de encomendas

| Comando | O que faz |
| --- | --- |
| `/rastrear QB123456789BR fone novo` | Começa a rastrear, com um apelido opcional, e mostra a última movimentação. |
| `/encomendas` | O que está a caminho e o que foi entregue nos últimos 7 dias. |
| `/desrastrear 2` | Para de rastrear a encomenda 2. |

- Usa a API do [PacoteVício](https://pacotevicio.dev), que detecta a transportadora pelo código: Correios, AliExpress/Cainiao, Shopee, Jadlog, J&T Express, Total Express e Anjun. Loggi não está coberta.
- Para a chave funcionar no plano Básico (grátis), o painel exige **telefone verificado** e o plano ativo. A chave tem o formato `pv1_…`. Se algo estiver errado, o Dudu mostra o motivo que a API devolveu.
- O plano grátis dá **1.000 consultas por mês** e pede um link para o PacoteVício abaixo do rastreio; por isso as mensagens terminam com um discreto "via pacotevicio.dev", sem prévia do link.
- Com a consulta a cada 4 h, só entre 7h e 23h, cada encomenda gasta cerca de 120 consultas por mês: dá para acompanhar umas 7 ao mesmo tempo sem sair do grátis. Ao ser entregue, a encomenda para de ser consultada; depois de 90 dias sem entrega, o Dudu desiste e avisa.
- Código ainda sem informação (recém-postado) fica guardado e o Dudu avisa na primeira movimentação.
- Se a cota do mês acabar ou a chave for recusada, chega um aviso (no máximo um por dia).

Preços e rastreios só são conferidos entre 7h e 23h, para não chegar aviso de madrugada.

### 💌 Convites do Amavio

| Comando | O que faz |
| --- | --- |
| `/convite Nome` | Pergunta "Gerar convite para Nome, válido por 7 dias?" com os botões **✅ Gerar** e **❌ Cancelar**. Ao confirmar, chama o Amavio e devolve o link para encaminhar. |
| `/convite Nome 72h` ou `/convite Nome 3d` | Mesma coisa, com outra validade (de 1 h a 30 dias). |
| `/convites` | Lista os 10 últimos convites gerados. |

- O botão vale 15 minutos e funciona uma vez só.
- Em erro de rede ou 5xx, aparece **🔁 Tentar de novo**. Em 401, o aviso é que o `INVITE_API_TOKEN` não bate. Em 400, aparece o motivo.

Por baixo, o Dudu chama:

```
POST {INVITE_API_URL}/internal/invites
Authorization: Bearer {INVITE_API_TOKEN}
{"note": "Ana e João", "expires_in_hours": 72}   # sem expires_in_hours = padrão de 168 h
```

A resposta `201` é `{"id", "url", "expires_at"}`. O Dudu não registra no log nem o nome nem o link.

## Configuração

Copie `.env.example` para `.env` e preencha:

| Variável | Obrigatória | Descrição |
| --- | --- | --- |
| `TELEGRAM_BOT_TOKEN` | sim | Token do bot, dado pelo @BotFather. |
| `TELEGRAM_ALLOWED_USER_ID` | sim | Seu user id numérico do Telegram (o @userinfobot mostra). |
| `INVITE_API_TOKEN` | sim | O mesmo `INVITE_API_TOKEN` do Amavio. |
| `INVITE_API_URL` | não | Padrão `http://api:8081`. Use o nome do serviço ou do container da API na rede do Amavio. |
| `AMAVIO_NETWORK` | não | Rede Docker do Amavio onde o Dudu entra. Padrão `weddingspages_default`. Só o `compose.yaml` usa. |
| `TIMEZONE` | não | Fuso dos lembretes. Padrão `America/Sao_Paulo`. |
| `DAILY_SUMMARY_HOUR` | não | Hora do resumo diário (0 a 23). Padrão `8`; `off` desliga. |
| `PACOTEVICIO_API_KEY` | não | Chave da API de rastreio ([pacotevicio.dev](https://pacotevicio.dev), plano grátis). Vazia desliga o `/rastrear`. |
| `GROQ_API_KEY` | não | Chave da Groq ([console.groq.com/keys](https://console.groq.com/keys), grátis). Liga a conversa com IA. |
| `GROQ_MODEL` | não | Modelo da Groq. Padrão `llama-3.3-70b-versatile`. |
| `GEMINI_API_KEY` | não | Chave do Google AI Studio, usada como reserva se a Groq falhar (ou sozinha). |
| `GEMINI_MODEL` | não | Modelo do Gemini. Padrão `gemini-flash-latest`. |
| `PRICE_CHECK_INTERVAL` | não | Intervalo entre checagens de preço. Padrão `6h`, mínimo `30m`. |
| `TRACKING_CHECK_INTERVAL` | não | Intervalo entre consultas de rastreio. Padrão `4h`, mínimo `30m`. |
| `INVITE_API_TIMEOUT` | não | Tempo máximo da chamada de convite. Padrão `10s`. |
| `DB_PATH` | não | Arquivo SQLite. Padrão `dudu.db`; no container, `/data/dudu.db`. |

Se alguma variável estiver faltando ou errada, o Dudu não sobe e diz qual é.

**Cuidado com o `INVITE_API_TOKEN`:** quem tem esse token cria convites e, portanto, contas no Amavio. Ele deve existir só no `.env` do Amavio e no do Dudu.

## Deploy na VM

O Dudu tem um compose próprio ([`compose.yaml`](compose.yaml)) que entra na rede do Amavio como rede externa. Assim ele alcança a porta 8081 sem que ela seja publicada na VM, e sobe e cai sem mexer no Amavio.

Primeira vez:

```bash
git clone https://github.com/eduardoluiz7/dudu.git ~/dudu
cd ~/dudu && cp .env.example .env && chmod 600 .env && nano .env
docker network ls                      # confira o nome da rede do Amavio e ponha em AMAVIO_NETWORK
docker compose up -d --build
docker compose logs -f
```

No Amavio, o serviço da API precisa de `INVITE_API_TOKEN` e de `INTERNAL_API_ADDR: 0.0.0.0:8081`, sem `ports` para a 8081.

Para atualizar:

```bash
cd ~/dudu && git pull && docker compose up -d --build
```

O banco fica no volume `dudu-data` e sobrevive a rebuilds. Ao atualizar, o Dudu cria sozinho as tabelas novas.

A imagem é `distroless` (cerca de 23 MB, sem shell e sem `curl`) e roda sem root.

### Testar o endpoint de convites a partir da VM

A imagem do Dudu não tem `curl`. Use um container descartável na mesma rede. **Isso cria um convite de verdade:**

```bash
docker run --rm --network weddingspages_default curlimages/curl -sS -X POST http://api:8081/internal/invites \
  -H "Authorization: Bearer $INVITE_API_TOKEN" -H "Content-Type: application/json" \
  -d '{"note":"teste","expires_in_hours":1}'
```

### Backup

O estado inteiro é o arquivo `/data/dudu.db`:

```bash
cd ~/dudu && docker compose cp dudu:/data/dudu.db ~/dudu-$(date +%F).db
```

Um `cron` diário levando essa cópia para o Object Storage da Magalu Cloud já resolve.

## Desenvolvimento

Requer Go 1.26.

```bash
go test ./...
```

Os testes usam servidores HTTP falsos no lugar do Amavio e das páginas, então não precisam deles nem do Telegram.

Para rodar fora do Docker, contra o Amavio rodando local, publique a porta interna só em loopback no compose do Amavio (`127.0.0.1:8081:8081`) e aponte o Dudu para ela:

```bash
set -a; . ./.env; set +a
INVITE_API_URL=http://127.0.0.1:8081 DB_PATH=./dudu.db go run ./cmd/dudu
```

Use um bot de teste no @BotFather para não disputar as mensagens com o Dudu da VM: o Telegram entrega cada mensagem a um só processo em long polling.

### Estrutura

```
cmd/dudu/              ponto de entrada
internal/config/       leitura das variáveis de ambiente
internal/invites/      cliente do endpoint de convites do Amavio
internal/linkmeta/     título e tipo de links, sem IA
internal/price/        preço de páginas de produto (JSON-LD, metatags), sem API paga
internal/tracking/     cliente da API de rastreio do PacoteVício
internal/store/        SQLite: fila, notas, lembretes, convites, alertas de preço, encomendas
internal/assistant/    lógica dos comandos, lembretes e resumo, sem depender do Telegram
internal/telegram/     adaptador do Telegram (long polling, whitelist, botões, agendador)
compose.yaml           deploy na VM, na rede do Amavio
```

Para um comando novo: trate-o em `internal/assistant` (que devolve texto e botões) e acrescente-o em `Commands()`. O adaptador do Telegram não precisa mudar.

## Próximas ideias (todas sem custo)

- `/stats` do Amavio: casamentos criados, publicados e RSVPs da semana. Precisa de um endpoint interno de leitura no Amavio, no mesmo modelo do de convites.
- Avisos do Amavio: o app chama o Dudu quando um casal publica o site ou paga.
- `/status` da VM: disco, memória e containers, com alerta quando o disco passar de 85%.
- Lembretes recorrentes, como "toda segunda 9h".
