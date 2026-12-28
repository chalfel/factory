# Factory

Você dá um objetivo e recebe PRs verificados para revisar. No caminho, o repositório melhora com os próprios erros.

```text
/factory deixe o parceiro baixar o extrato em CSV
```

O [pstack](https://github.com/cursor/plugins/tree/main/pstack) faz a engenharia. A factory acrescenta uma entrada única, regras que o agente não consegue ignorar por descuido e a decisão de quando melhorar.

## Instalar

### Em cada computador

Requer Go, git, Node e o [`gh`](https://cli.github.com) autenticado com `gh auth login`.

```bash
GOBIN=~/.local/bin go install github.com/chalfel/factory@latest
~/.local/bin/factory skills
```

O pstack é instalado à parte. No Claude Code, use o plugin oficial, digitando dentro dele:

```text
/plugin marketplace add cursor/plugins
/plugin install pstack@cursor-plugins
```

O pstack oficial não tem versão para o Codex. Nele, use o [`backnotprop/pstack`](https://github.com/backnotprop/pstack), um espelho mantido por outra pessoa, com adaptações:

```bash
npx skills add backnotprop/pstack -g -a codex
```

`~/.local/bin` precisa estar no `PATH`. Sem isso, o bloqueio não funciona e nada avisa. Confira com `factory help` em um terminal novo. Se não achar o comando, no zsh:

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
```

Pronto: `/factory` aparece em todos os seus projetos. **Para atualizar,** repita o `go install` e o `factory skills`. O plugin do pstack se atualiza com `claude plugin update pstack@cursor-plugins`.

### Em cada projeto

Uma vez só, e vale para todos os computadores depois do merge. Abra o agente no projeto e digite `/setup-factory` (no Codex, `$setup-factory`). Ele olha o que o projeto já tem, faz só o que falta e abre um PR:

| Parte | O que você ganha |
|---|---|
| Base | Os hooks, o comando de verificação, as rotas e a branch principal, com o bloqueio testado |
| Inventário | O mapa do software na página Inventory |
| Prints da jornada | O antes e depois de cada passo na página PR |

A base é obrigatória; as outras, você escolhe. Se você esquecer, o `/factory` começa por aí.

Os hooks do git são ligados junto. O git não os leva em um clone novo, então o `/factory` confere e liga no começo de cada uso.

`factory install --check` diz se o projeto está em dia, e `factory skills --check` diz se as skills estão.

## Usar

| Você digita | O que acontece |
|---|---|
| `/factory <objetivo>` | Planeja, constrói, verifica e abre os PRs. Se for grande, começa pelo plano de produto |
| `/factory KD-12` | Constrói essa issue |
| `/factory docs/plano.md` | Constrói um plano que você já fez, com o Superpowers ou como preferir |
| `/factory next` | Constrói a issue mais importante que já pode começar |
| `/factory plan` | Planeja a direção, um projeto ou o ciclo. Não constrói nada |
| `/factory "um cliente pediu..."` | Procura o problema por trás do pedido e registra |
| `/inventory` | Monta o grafo do software: telas, rotas, jobs, serviços e jornadas. Se já existe, conserta o que ficou para trás |
| `/inventory o que quebra se eu mudar a fatura?` | Responde pelo grafo |
| `/journeys` | Liga os prints da jornada no projeto. Se já estão ligados, confere se duas rodadas dão iguais |
| `/journeys reembolso` | Acrescenta essa jornada |
| `/factory status` | PRs abertos, o que espera você e o que está na hora de melhorar |
| `/factory improve` | Roda a melhoria pendente |

Cada issue sai em **um PR autocontido**, a partir da branch principal, com tudo que ela precisa (front, backend, migration) e os artefatos (antes e depois, demo). Uma milestone inteira só vai em um PR quando as issues são inseparáveis, e o agente avisa antes. Uma issue que depende de outra espera o merge dela. PRs empilhados, só se você pedir.

Por baixo roda o `autopilot-stack` do pstack, sem a pilha: um agente responsável por PR, verificação por quem não escreveu o código e **nenhum merge**.

Quando o objetivo pede vários PRs, você aprova duas vezes antes de qualquer código:

| | Plano de produto | Plano técnico |
|---|---|---|
| Responde | Qual problema, para quem, por que agora, o que muda e o que fica fora | Quais PRs, em que ordem, como verificar |
| A IA | Junta evidência, questiona e recomenda | Decide o que dá para desfazer |
| Você | Decide | Aprova o plano e as escolhas difíceis de desfazer |

Se a parte técnica mostrar que o produto aprovado é caro ou inviável, isso volta para você como pergunta. Bug, mudança de um PR só e issue que você indicou vão direto.

### Planeje com o que quiser

A factory se encaixa no seu plano, e não o contrário. Com o [Superpowers](https://github.com/obra/superpowers), por exemplo:

1. Faça o brainstorm e deixe ele escrever o plano (`writing-plans`).
2. Quando ele perguntar como executar, digite `/factory` com o arquivo do plano.

O que você decidiu não é perguntado de novo. Se tudo for uma mudança só, a factory constrói. Se houver partes que você poderia aceitar sozinhas, ela mostra em quais PRs vai dividir e espera o seu ok. As tarefas, os arquivos e os testes do plano valem; o jeito dele de executar e fazer merge, não.

O bloqueio também recusa um `git merge` ou `git pull` que leve outra branch para dentro da principal na sua cópia. Atualizar a principal com o GitHub continua liberado.

## No Rex

O [Rex](https://www.superlogical.com/rex) é um terminal com abas e painéis que continuam rodando no servidor. A factory se encaixa nele de dois jeitos: a tela vira um painel, e cada trabalho ganha uma aba com seu agente.

| Onde | O quê |
|---|---|
| Computador em que você abre o Rex, como o Mac | `factory rex`, uma vez. Põe as ações e as teclas no Rex |
| Computador em que o código está, como um servidor Linux | `factory`, `claude` e `gh` no `PATH`. Rode `claude` uma vez em cada projeto e aceite confiar na pasta |

Teclas, que você pode trocar em `~/.config/rex/init.lua`:

| Tecla | Faz |
|---|---|
| `⌥⌘G` | Abre a tela em uma aba, no projeto do painel atual |
| `⌥⇧⌘G` | Abre a tela ao lado do painel atual |

Na paleta de comandos, **Factory: Start Work…** pergunta o que fazer e abre o agente.

`factory start KD-12` abre uma aba com um agente, em um worktree só dele. Também aceita o arquivo de um plano ou um pedido entre aspas. Na aba Tasks da tela, a tecla `s` faz o mesmo. Por isso uma sessão pode ser o seu PO: ela planeja com você e abre as outras.

A aba Tasks mostra o que cada agente está fazendo, a cada 2 segundos: se espera você (e para quê), se trabalha ou se terminou a vez dele. A tecla `s` leva até a aba do agente. Quem não tem issue na lista aparece no topo, em Agents, inclusive nos projetos do Linear. O estado vem do próprio agente; o Claude Code já o envia ao Rex.

O agente é o Claude Code. Para usar outro, ponha em `.factory/config.json`, por exemplo:

```json
"session": ["codex", "$factory {work}"]
```

`{name}` é um nome curto do trabalho, para a pasta e a branch.

## A tela

```bash
factory ui                      # o projeto em que você está
factory ui ~/dev/kido ~/dev/site  # vários de uma vez
```

| Página | Mostra |
|---|---|
| Plan | O quê e por quê: projetos e iniciativas, com o progresso. Os propostos em um PR aberto vêm primeiro |
| Design | Como cada projeto vai ser feito. Trabalho pequeno não precisa |
| Tasks | As issues, com o status que o git mostra |
| PR | PRs abertos, em pilha, com checks, descrição, diff e o que muda no inventário. Se mexe em tela, os prints de cada passo da jornada: `v` abre o antes e depois no navegador |
| Inventory | O que o software tem e quem usa o quê. `/` busca, `n` escolhe uma ligação e `enter` vai até ela |

Um fluxograma Mermaid (`flowchart` ou `graph`) em um plano ou PR aparece desenhado como árvore: `◇` é uma decisão e `↑` aponta para algo que já apareceu acima. Os outros tipos, e o que a tela não souber desenhar por inteiro, continuam como código.

Ao mudar de página, a tela continua no mesmo projeto. Em um terminal estreito, o item vai para baixo da lista; em um pequeno, a lista e o item se revezam. O rodapé mostra as teclas que cabem. `e` abre o arquivo no seu `$EDITOR`. `a` aprova um PR no GitHub depois de você confirmar, e só se ele não mudou desde que você leu. A tela não faz merge e não inicia agentes.

Ela se atualiza sozinha. Uma mudança em plano, issue ou branch desta cópia aparece em cerca de 2 segundos, e uma em PR, em cerca de 5 (20 nos projetos que não estão abertos na tela). Com um check rodando, ela relê o GitHub a cada 15 segundos. Ela não faz `git pull`: o que outra pessoa juntou na branch principal aparece em Plan depois do seu.

Plan, Design e Tasks leem o tracker em Markdown. Em um projeto no Linear, só PR e Inventory têm conteúdo por enquanto.

## Os prints da jornada

Quando um PR mexe em tela, o agente tira um print por passo da jornada, antes e depois da mudança.

```text
Journey Comprador paga pelo link      v opens it
  1 Abre o link                             same
  2 Paga com cartão                   changed 1%
  3 Vê o recibo                              new
```

- **`/journeys`** monta isso uma vez: aproveita o teste de navegador que o projeto já tem, prova que duas rodadas dão iguais e deixa um comando em `shots`, no `.factory/config.json`.
- **`factory shots <pasta>`** guarda `<jornada>/<passo>.png` como a cara do commit atual. Serve qualquer ferramenta que grave PNG.
- **`factory shots`** compara com o commit de onde a branch saiu, pixel a pixel, e grava a página com o antes e depois. O que mudou aparece contornado.

Os prints ficam no diretório do git desta cópia, por 60 dias. Todos os worktrees veem, mas nada vai para o repositório: quem está em outro computador não os recebe. Use só dados fictícios.

## O inventário

É o mapa do software: telas, rotas da API, jobs, serviços externos e as jornadas que passam por eles.

- **O programa acha o que existe**, pelos padrões em `.factory/inventory.json`. Um OpenAPI já traz a própria explicação.
- **A IA explica o resto** em Markdown, no próprio repo, e liga uma coisa à outra.
- **`factory inventory`** aponta o que não tem explicação, o que saiu do código e a ligação quebrada. Ele não sabe se a explicação é verdadeira; isso você vê na revisão.
- **`factory inventory diff`** diz o que a branch muda no inventário e quem depende disso.

`/inventory` cria o primeiro. Depois, cada PR atualiza a parte que mudou.

## Onde ficam as issues

`/setup-factory` pergunta: Linear ou arquivos Markdown. É um ou outro por projeto, sem sincronizar. Os dois seguem o [Linear Method](https://linear.app/method) completo: direção, metas, prioridade, projetos curtos, ciclos, issues em linguagem simples, design, feedback, lançamentos e changelog.

| | Linear | Markdown |
|---|---|---|
| Onde fica | No Linear, pelo MCP | Em uma pasta do repo |
| Status | As automações de git do Linear | Calculado pelas branches e PRs |
| Fim de ciclo | O Linear move o que sobrou | `factory issues` move o que sobrou |
| Milestone concluída | O `/factory` confere quando é usado | `factory due` percebe sozinho |
| Conferir o método | O agente | `factory issues check` |

No Markdown, planejar também passa por PR, e uma issue criada em uma branch só aparece nas outras depois do merge. Para um time, o Linear é mais prático.

Você decide direção, prioridade, spec e o que vai em cada ciclo. Também é você quem fala com usuários e publica lançamentos. O agente prepara.

## O que é programa e o que é IA

| Parte | Quem faz |
|---|---|
| Recusar merge, push na branch principal e exibição de `.env` | `factory guard` e `factory pre-push` |
| Registrar falhas do check | `factory watch` |
| Decidir se está na hora de melhorar | `factory due` |
| Provar que uma trava pega o erro | `factory prove` |
| Status, próxima issue e regras do método no Markdown | `factory issues` |
| Achar rota, tela ou job sem explicação | `factory inventory` |
| Dizer que passo da jornada mudou de cara | `factory shots` |
| Achar funcionalidade fora do guia de testes | `factory map` |
| Planejar, programar, achar a causa e escrever a trava | IA, pelas skills |
| Aprovar e fazer merge | Você |

O bloqueio evita descuido. Quem quiser contornar consegue escrever o comando de outro jeito.

## Quando melhora

| Gatilho | Roda | Padrão |
|---|---|---|
| A mesma falha em branches e commits diferentes | `correct` | 2 |
| Milestone concluída | `correct` e `reflect` | sempre |
| PRs com merge desde a última rodada | `correct` | 10 |
| Commits em um PR depois de aberto | `reflect` | 4 |

`/factory` confere isso no fim de cada entrega. Para conferir também sem ninguém usando, agende `factory run`: sem nada pendente, ele não chama o agente. Só uma melhoria espera revisão por vez, e `factory run` não faz push.

A contagem de commits é aproximada, porque um rebase muda as datas.

## O que fica no projeto

As skills são iguais para todos e ficam na sua máquina, em `~/.claude/skills` e `~/.agents/skills`. Mude-as aqui, neste repo. No projeto fica só o que é dele:

| Arquivo | Conteúdo |
|---|---|
| `.claude/settings.json`, `.codex/hooks.json` | O hook que chama `factory guard`. O resto do arquivo é preservado |
| `.factory/config.json` | Os valores do projeto, para editar à vontade |
| Skills `verify-*`, testes e travas | O que o projeto aprendeu |

Sem o programa instalado, o hook não faz nada e o agente trabalha sem o bloqueio.

## Agentes

`agent`, em `.factory/config.json`, é quem `factory run` chama. Serve qualquer agente com linha de comando.

| Agente | Configuração |
|---|---|
| Claude Code | `["claude", "-p", "{prompt}", "--permission-mode", "auto", "--max-budget-usd", "10"]` |
| Codex | `["codex", "exec", "-s", "workspace-write", "{prompt}"]` |

- **Codex:** aprove o hook uma vez com `/hooks`. O sandbox não deixa commitar, então a factory guarda o trabalho em um commit no fim.
- **Outros agentes:** as skills seguem o formato de [agentskills.io](https://agentskills.io). O bloqueio precisa de um hook que chame `factory guard '<comando>'`. Ainda não testamos.

## Desenvolver

```bash
go vet ./... && go test ./...
```

## Créditos

A engenharia vem do [pstack](https://github.com/cursor/plugins/tree/main/pstack), que é instalado à parte. O planejamento segue o [Linear Method](https://linear.app/method), resumido com nossas palavras. Este projeto não tem ligação com a Linear nem com a Cursor.

## Licença

[MIT](LICENSE).
