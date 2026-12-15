# 設定檔

`.ai/config.yaml` 是專案對 AWK 說的話：有哪些 repo、往哪個分支合併、用什麼指令建置與測試。`awkit init` 寫下第一份。

- 改過之後執行 `awkit generate`：`CLAUDE.md`、`AGENTS.md`、`.claude/rules/_kit/` 與 CI workflow 都是從這份檔案產生的。
- 常改的部分也可以在工作台（`awkit ui`）的「設定」頁改：它會連同 `awkit generate` 產生的檔案開成 PR，CI 過了就合併，見[工作台](workbench.md#設定)。
- `awkit validate` 檢查這份檔案，並列出**檔案裡有、但沒有任何程式會讀的鍵**：舊版寫下而現在不用的、拼錯的。那些鍵不會有任何作用，可以刪掉。
- 沒寫的鍵用預設值。必填的只有 `project.name`、`project.type`、`git.integration_branch`，以及每個 repo 的 `name` 與 `path`。

規劃議會的名冊是另一個檔案，見[最後一節](#名冊airosteryaml)。

---

## 新專案的設定檔

`awkit init --preset godot-go` 寫下的就是這些；其他的鍵都用預設值，要改再加。

```yaml
version: "1.4"

project:
  name: "demo"
  type: "monorepo"

repos:
  - name: backend
    path: backend/
    type: directory
    language: go
    verify:
      build: "go build ./..."
      test: "go test ./..."
  - name: frontend
    path: frontend/
    type: directory
    language: csharp
    verify:
      build: "dotnet build"
      test: "dotnet test"

git:
  integration_branch: "develop"
  release_branch: "main"

rules:
  custom:
    - backend
    - frontend
    - testing

agents:
  implementer:
    backend: codex

review:
  score_threshold: 7
  merge_strategy: squash
```

---

## `version`

設定檔格式的版本，目前是 `"1.4"`。`awkit upgrade` 看到較舊的版本會把檔案轉成新格式，原檔留一份 `.bak`；檔案的縮排、空行與註解照原樣留著，只動它搬的那幾個鍵。沒有這個鍵會被當成 `"1.0"`。

`"1.3"` 把「誰來寫程式」的設定從 `worker` 搬到 [`agents.implementer`](#agents)。還沒 upgrade 的檔案照樣能用：舊的鍵照讀，`awkit validate` 會列出它們的新名字。`"1.4"` 拿掉只有舊版主控讀的鍵（見 [`agents`](#agents) 的「拿掉的鍵」）；留著它們的檔案照樣能用，`awkit validate` 會說它們沒有東西讀。

## `project`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `name` | 必填 | 專案名稱，出現在 `CLAUDE.md` 與 `awkit status` |
| `type` | 必填 | `single-repo` 或 `monorepo`。`monorepo` 時，產生的 git 規則會列出各個 repo；有 submodule 的 monorepo 另外多一個檢查 submodule 的 CI workflow |
| `description` | 空 | 給讀這份檔案的人看；AWK 不讀它 |

## `repos`

一張票只會給一個 repo（票的 `awk-ticket` 區塊的 `repo:`），它的 `paths` 要在那個 repo 的 `path` 底下。`root`（repository 根目錄）永遠可以用，不必列出來；列出來是為了給它建置與測試指令。

| 鍵 | 預設 | 說明 |
|---|---|---|
| `name` | 必填 | 票券用來指名這個 repo 的名字，大小寫不拘 |
| `path` | 必填 | 相對於 repository 根目錄的路徑；`root` 是 `./` |
| `type` | `directory` | `root`：repository 本身。`directory`：同一個 repository 裡的資料夾。`submodule`：git submodule，awkit 先在 submodule 裡 commit、push，再更新外層的參照 |
| `language` | 空 | 任何名稱都可以。`go`、`csharp`／`godot`／`dotnet` 會讓 CI workflow 先裝好工具鏈；`go`、`csharp`、`typescript`／`javascript`、`python` 會讓審查逐一核對測試名稱。其他語言只執行你給的指令 |
| `verify.build`、`verify.test` | 空 | 建置與測試指令。執行者交出改動、開 pull request 前執行，審查時測試會再跑一次，CI workflow 也用同一組。兩個都沒設的 repo 不會有 CI workflow，也沒有任何東西能證明變更是對的：**開工前要填** |
| `verify.setup` | 空 | 執行者開始寫之前先跑的指令（安裝相依套件）。沒填時依語言推斷：Node 用 `package_manager` 指定的工具安裝，Python 執行 `pip install -r requirements.txt`，.NET 執行 `dotnet restore`；其他語言不做事。CI workflow 只在有填的時候才有這一步 |
| `package_manager` | `npm` | `npm`、`yarn` 或 `pnpm`；只在 Node 的 repo 沒填 `verify.setup` 時有用 |

指令在 repo 的目錄裡執行；在 Windows 上透過 Git Bash。

## `git`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `integration_branch` | 必填 | pull request 合併進去的分支。工單的分支從它切出來，所以它必須已經在 `origin` 上 |
| `release_branch` | `main` | 發版用的分支。只有一條主幹的專案，兩個鍵填同一個分支 |

`awkit init` 會填 repository 裡已有的分支：有 `develop` 就是 `develop` 合併、預設分支發版；沒有就是單一主幹。

commit 訊息與 pull request 標題的格式固定是 `[type] subject`（例如 `[feat] add login endpoint`），不是設定。

## `github`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `repo` | 空 | `owner/name`。空的時候用 `gh` 從 `origin` 認出來的 repository |

工作流程用九個標籤記錄每張票走到哪裡：`ai-task`、`in-progress`、`pr-ready`、`review-failed`、`worker-failed`、`needs-human-review`、`merge-conflict`、`needs-rebase`、`completed`。`awkit run` 開始時會建立缺少的標籤。**這些名字不能改**：設定檔的 `github.labels` 若寫了別的名字，`awkit validate` 會報錯，run 也不會開始。

## `rules`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `kit` | `[git-workflow]` | kit 的規則，`awkit generate` 寫到 `.claude/rules/_kit/`，升級時會更新 |
| `custom` | `[]` | 專案自己的規則。名稱 `backend` 對應 `.claude/rules/backend.md`；列在這裡，`AGENTS.md` 才會列出它與它適用的檔案，執行者才知道哪些票要讀它。新專案這裡列的是 `awkit init` 寫下的起始規則。檔案不存在時 `awkit generate` 會警告 |

寫規則的方式見 [Skills 與規則](skills.md)。

## `agents`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `implementer.backend` | `codex` | 誰來寫程式（執行者）：`codex`、`claude-code` 或 `agy`（Google Antigravity 的 CLI，用 Gemini 的模型，見下面的 [agy](#agy)）。對應的 CLI 必須裝好並登入，`awkit doctor` 會檢查。`claude-code` 需要支援 `--settings`、`--setting-sources` 與 `dontAsk` 權限模式的 Claude Code：執行者只帶 awkit 為它寫的設定執行（見 [`worker`](#worker) 一節的說明），太舊的 CLI 不會被執行 |
| `implementer.model` | Claude Code 是 `sonnet`；Codex 用它自己的預設 | 寫程式用的模型，寫 backend 自己的名稱 |
| `implementer.effort` | 不設 | 寫程式時想得多深，越高越仔細，也越慢、越花錢。Claude Code 與 agy：`low`、`medium`、`high`、`xhigh` 或 `max`；Codex：每個模型不同，`codex debug models` 列出每個模型收的（2026-12 的模型是 `low`、`medium`、`high`、`xhigh`、`max`、`ultra`，有的還有 `persistent`；舊的模型有 `minimal`），awkit 接受這些說法，某個模型收不收由 Codex 決定，設定頁只給那個模型收的。不設就用 CLI 自己的預設。其他值是錯誤 |
| `implementer.minutes` | `30` | 寫程式的一次嘗試最多幾分鐘，最多 240 |
| `implementer.usd` | 不限 | 寫程式的一次嘗試最多花多少美元。只有 Claude Code 會回報金額；Codex 與 agy 只受時間限制 |
| `reviewer.backend`、`reviewer.model`、`reviewer.effort`、`reviewer.minutes`、`reviewer.usd` | `claude-code`；模型與執行者不同（執行者是 Claude Code 的 `opus` 時用 `sonnet`，否則用 `opus`）；20 分鐘；不限金額 | engine 的審查者。它只能讀檔，不能執行指令；`minutes` 最多 120。換 backend 時模型與 effort 從那個 backend 的預設開始 |
| `resolver.backend`、`resolver.model`、`resolver.effort`、`resolver.minutes`、`resolver.usd` | 跟執行者一樣（`implementer` 的 backend、模型、effort）；20 分鐘；不限金額 | engine 的解衝突者：在 rebase 停住的 worktree 裡只改衝突的檔案，engine 檢查後才繼續、push。`minutes` 最多 120 |
| `tester.backend`、`tester.model`、`tester.effort`、`tester.minutes`、`tester.usd` | `claude-code`、`sonnet`；15 分鐘；不限金額 | engine 的測試者：[`review.jittest`](#review) 打開時，審查前替這次的改動另寫一批測試的那個角色。沒打開就用不到。`minutes` 最多 60。`model` 沒寫而測試者是 Claude Code 時，讀以前的 `review.jittest.model` |
| `judge.backend`、`judge.model`、`judge.effort`、`judge.minutes`、`judge.usd` | 審查者用的那個 CLI；那個 CLI 的小模型（Claude Code 是 `haiku`）；2 分鐘；不限金額 | 判讀者：注入判讀、內容審核與寫到 GitHub 的個資，都是它讀（見 [`guardrails`](#guardrails)）。它沒有任何工具，所以 `backend` 除了 `claude-code`、`codex`、`agy`，也可以寫 [`providers`](#providers) 裡的一個名字，改問那一家的 API；`model` 沒寫就用那個 provider 的 `model`。`minutes` 最多 15 |
| `triage.backend`、`triage.model`、`triage.effort`、`triage.minutes`、`triage.usd` | 審查者用的那個 CLI；那個 CLI 的小模型（Claude Code 是 `haiku`）；2 分鐘；不限金額 | 分診：一張工單的某個步驟出了 engine 沒有固定處置的錯（例如 `git fetch` 失敗、PR 讀不到）時，engine 問它這張工單接下來怎麼辦（見 [`engine`](#engine) 的「步驟出錯時」）。它沒有任何工具，看得到的只有錯誤與那一步的 log；和判讀者一樣，`backend` 也可以寫 [`providers`](#providers) 裡的一個名字。`minutes` 最多 15 |
| `interpreter.backend`、`interpreter.model`、`interpreter.effort`、`interpreter.minutes`、`interpreter.usd` | 審查者用的那個 CLI；那個 CLI 的小模型（Claude Code 是 `haiku`）；2 分鐘；不限金額 | 白話指令的翻譯：你在工作台的執行頁用一句話說要對哪幾張工單做什麼（「12 先暫停，15 排最前面」），它翻成指令給你確認，你按送出才算數（見[工作台](workbench.md#執行)）。它沒有任何工具，看得到的只有你那句話和工單的清單（編號、標題、狀態）；和判讀者一樣，`backend` 也可以寫 [`providers`](#providers) 裡的一個名字。`minutes` 最多 15 |

這四組設定超出角色允許的範圍（例如設了 backend 沒有的值、`minutes` 超過上限）時，engine 不會啟動，並說明是哪一項。`awkit validate` 與工作台設定頁存檔前也做同一個檢查，不用等到開始工作才知道。這三組也可以在工作台的「設定 → 專案設定」改。

**`implementer` 的舊名。** 1.3 以前這些設定放在別的地方。檔案裡還有舊的鍵時照讀，每一項各自算：新的鍵沒寫那一項，才讀舊的；兩邊都寫，新的算數。`awkit upgrade` 會把它們搬過來。

| 現在的鍵 | 以前的鍵 |
|---|---|
| `implementer.backend` | `worker.backend` |
| `implementer.model`、`implementer.effort` | `worker.claude_code.model`、`worker.claude_code.effort`。它們是 Claude Code 的名稱，所以只有執行者是 Claude Code 時才讀；執行者是 Codex 時，upgrade 直接拿掉 |
| `implementer.minutes` | `timeouts.codex_minutes` |

**拿掉的鍵。** 1.4 起，只有舊版主控那條路讀的鍵拿掉了：`agents.builtin`、`agents.custom`、`escalation.retry_delay_seconds`、`worker.codex.full_auto`、`worker.claude_code.max_turns`、`worker.claude_code.dangerously_skip_permissions`、`review.jittest.timeout_seconds`。檔案裡還有它們時不會出錯，`awkit validate` 會列出來說沒有東西讀；`awkit upgrade` 把它們拿掉。以前由 `agents.custom` 產生的 `.claude/agents/<name>.md`，`awkit generate` 會刪掉；專案自己放在 `.claude/agents/` 的檔案不動。

### agy

`agy` 是 Google Antigravity 的 coding agent CLI，用 Gemini 的模型。它的登入存在你電腦的認證管理員（Windows 的「認證管理員」、macOS 的鑰匙圈、Linux 的 secret service）。每個角色都可以選它。

- **安裝與登入**：從 https://antigravity.google/download 安裝，裝好在終端機跑一次 `agy` 登入。有角色用它時，`awkit doctor` 會檢查它在不在、夠不夠新：要有 `--gemini_dir`、`--input-format`、`--json-schema`、`--agent`，太舊就 `agy update`。登入不另外檢查，因為會花額度；沒登入時，第一次執行就會說。
- **模型與想多深**：模型照 agy 的名稱寫，例如 `gemini-4-neon-high`、`gemini-4-carbon-medium`，`agy models` 列出全部；沒寫就用 agy 自己的預設。想多深是 `low`、`medium`、`high`、`xhigh` 或 `max`，有的模型只收其中幾個。
- **金額**：agy 不回報金額，所以 `usd` 對它沒有作用，只受時間限制（和 Codex 一樣）。
- **容器模式**（預設）：執行者、審查者、解衝突者、測試者選 agy 時，代理的映像會多裝一份固定版本的 agy（執行檔約 300 MB，沒有角色用它的專案不裝）。
  - 把角色改成 agy 之後，要再跑一次 `awkit image build`；`awkit doctor` 的「Agent image」會說映像還對不對得上。
  - 容器裡沒有你的登入：登入由你電腦上的 agy 出示給 awkit，見[容器裡的代理用誰的登入](#容器裡的代理用誰的登入)。所以你的電腦上也要裝著 agy、而且登入著。
  - 判讀者、議會、濃縮教訓沒有工具，在你的電腦上跑，不進容器。
- **awkit 給 agy 的設定**：放在 awkit 自己的資料夾，用 `--gemini_dir` 交給 agy。位置是 Windows 的 `%APPDATA%\awkit\agy`、macOS 的 `~/Library/Application Support/awkit/agy`、Linux 的 `~/.config/awkit/agy`，環境變數 `AWKIT_AGY_DIR` 可以換地方。
  - 你自己的 `~/.gemini`（規則、技能、外掛、MCP、hook）不會被讀，也不會被改。
  - 裡面有每個工具層級的 agent（例如審查者只能讀檔）、讓每個工具呼叫都先問 awkit 指令政策的 hook，以及讓 agy 自己不審的設定。
  - 每次執行完，那次的對話紀錄會刪掉。
- **指令政策**：和其他 CLI 一樣（見 [`guardrails`](#guardrails)），由 awkit 掛在 agy 上的 hook 在每個工具呼叫之前問。agy 有兩種情形不會問：
  - hook 程式本身掛掉或逾時，agy 會放行（agy 的設計）。
  - agy 的 hook 會不會執行，由 Google 那邊下發的設定決定；那個設定關掉時，hook 不執行，agy 也不會說。

  所以 awkit 在每次執行結束時核對：agy 做過的每個工具呼叫，都要有一筆「問過指令政策」的紀錄。少一筆，那次執行就算失敗、結果不採用，錯誤訊息會列出是哪幾個呼叫，防護紀錄也會記一筆（`tool-policy/1#unchecked`）。在容器模式下，那個沒問過的呼叫是做在容器裡；在你的電腦上跑（`isolation: host`）時，它已經在你的電腦上做了，awkit 只能讓你知道。
- **讀到的說明**：有工具的角色在工作區裡跑，會讀那裡的 `GEMINI.md`、`AGENTS.md`；沒有工具的角色在空資料夾裡跑，不讀。
- **agy 的資料夾**：寫專案裡的 `.gemini/`、`.agents/`（agy 從那裡讀 hook 與規則）和寫 `.claude/`、`.ai/` 一樣，要工單允許（`allow_script_changes`）。awkit 的 agy 資料夾任何角色都不能寫。

## `worker`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `backend` | | 舊名：現在是 [`agents.implementer.backend`](#agents)。還在檔案裡時照讀 |
| `claude_code.model` | | 舊名：現在是 [`agents.implementer.model`](#agents)。執行者是 Claude Code 時照讀 |
| `claude_code.effort` | | 舊名：現在是 [`agents.implementer.effort`](#agents)。執行者是 Claude Code 時照讀 |
| `knowledge_graph` | `auto` | `auto`：專案有 `.understand-anything/knowledge-graph.json` 時，把和這張票有關的一小段放進執行者的 prompt。`off`：不放 |

**同時做幾張工單**是 [`engine`](#engine) 的設定。

**`awkit run` 怎麼寫一張工單。** 寫程式的是 engine 的執行者（主機模式與容器模式都是）：
1. 準備這張工單的 worktree 與分支；分支在 GitHub 上已經有了，先接上那一版（有人推過也不會蓋掉）。
2. 先跑 repo 的 `verify.setup`（沒寫就依語言推，例如 `npm ci`）裝好相依。沒過就算這次失敗。
3. 執行者寫程式，答「寫好了」、「不用改」或「做不到」。做不到就交給你，不重試。
4. awkit 檢查改動：工單的 `paths`、受保護的檔案、密鑰。答「寫好了」卻沒有任何改動，算失敗（多半是寫檔被擋下了），不會當成不用改把工單關掉。
5. 跑工單的驗證指令，沒寫就跑設定的 `verify.build` 與 `verify.test`。
6. commit、push、開 PR，交給審查。

檢查或驗證沒過，原因與輸出的尾端會交給下一次；試到次數用完就交給你（`worker-failed`），次數見 [`escalation.retry_count`](#escalation)。一次寫程式的時間上限是 `agents.implementer.minutes`。

Codex 在你的電腦上寫程式時，不讀你的 Codex 設定，只帶兩項進去：Windows 的沙箱（`[windows] sandbox`），以及登入存在哪裡（`cli_auth_credentials_store`，例如登入存在系統 keyring）。

**執行者能做什麼。** Claude Code 寫程式時，只帶 awkit 為那一次寫的設定執行：不讀你的、也不讀專案的 Claude Code 設定；寫程式要用的工具直接允許，其他的不問就拒絕；每一個工具呼叫都先經過 `awkit guard tool` 檢查。它不能用 `gh`、不能 push 或 commit（那是 awkit 的事）、不能連外（`curl`、`wget`、網頁工具）、不能讀放憑證的地方（`~/.ssh`、gh 與 Claude Code 的登入資料）、不能印出環境變數，也不能改 `.git/`；`.claude/` 與 `.ai/` 只有工單設了 `allow_script_changes: true` 才能改。agy 寫程式時也一樣：只帶 awkit 給它的設定（見 [agy](#agy)），工具只有讀、改、寫檔與執行指令，每一個工具呼叫都先經過 `awkit guard tool`。每種 backend 都只拿到建置與工具鏈需要的環境變數，以及它自己的登入變數：`GH_TOKEN` 這類 token 不會給它。被擋下的呼叫寫進事件（`awkit events --all --type guardrail_verdict`）。

## `engine`

`awkit run` 的 engine 同時做幾件事。

| 鍵 | 預設 | 說明 |
|---|---|---|
| `max_parallel` | `1` | 同時在跑的步驟。執行者寫一張工單、審查一個 PR、解一次衝突，各算一步；合併不算（見下面的合併佇列）。它也是進行中工單的上限：寫、審、解衝突中的工單到了這個數字，就不再開新的工單。`1` 是一次一張；`0` 或負數都當作 `1` |
| `max_per_backend` | 不限 | 每個 agent backend 同時在跑的步驟，例如 `{codex: 2, claude-code: 1}`。一步算在做那一步的角色的 backend 上：寫是 `agents.implementer`，審查是 `agents.reviewer`，解衝突是 `agents.resolver`。`review.jittest.enabled` 打開時，審查那一步先由測試者（`agents.tester`）寫測試，所以它同時也算在測試者的 backend 上（兩個是同一個 backend 就只算一件）。只接受 `claude-code` 與 `codex`，數字至少是 `1`；沒列的 backend 只受 `max_parallel` 限制 |
| `budget.lane_usd` | `0`（不限） | 一張工單最多花多少美元，所有派工加起來（重開也不歸零）。只算 backend 回報了的金額：Codex 不回報金額，它的派工不算進來 |
| `budget.lane_minutes` | `0`（不限） | 一張工單的 AI 最多跑幾分鐘，所有派工加起來。每個工具都有時間，用 Codex 也管得住 |
| `budget.run_usd` | `0`（不限） | 一輪 `awkit run` 最多花多少美元（同上，只算回報的金額） |
| `budget.run_minutes` | `0`（不限） | 一輪的 AI 最多跑幾分鐘 |
| `anomalies.rounds` | `3` | 一張工單最多被送回執行者幾次（審查要求修改、合併前的檢查沒過），再多就暫停。`0` 是不檢查 |
| `anomalies.spike` | `3` | 一次 AI 執行用的 token，最多是平常的幾倍（同一個角色、同一個工具最近 20 次的中位數，至少要有 5 次才比），再多就暫停。`0` 是不檢查；要檢查至少是 `1` |
| `anomalies.repeated` | `3` | 同一條防護規則在一張工單的幾個步驟裡擋下或標記 AI 的動作，就暫停。只算 AI 自己做的事：被擋下的工具呼叫、AI 回報內容想操控它。`0` 是不檢查 |
| `triage.max` | `3` | 一張工單的步驟出錯時，最多問分診幾次（見下面「步驟出錯時」）。`0` 是不問 AI：步驟一出錯，那張工單就等你處理。最多 `10` |

**預算到了。** 一張工單的用量到了它的預算，那一步做完就暫停，issue 上會留言說用了多少；按「接著做」（`awkit lane resume`）讓它再走一步，要讓它一路做完就把預算調高。審查通過、在合併佇列等合併的不暫停，合併不花錢。一輪的用量到了 `run_usd` 或 `run_minutes`，不再開始新的執行者、審查與解衝突，在跑的做完，合併佇列照樣把審查通過的合併完，這一輪就停下，原因是「預算用完了」。工單已經都做完、或剩下的都在等你時，照那個原因結束。`awkit status` 列出這一輪與每張工單用了多少：金額（只算回報的）、分鐘、token；工作台的執行頁與工單側欄也有，還有對預算的進度條。`budget` 與 `anomalies` 也可以在工作台的「設定 → 專案設定 → 預算與異常」改。

**看起來不對勁時。** 上面三條異常規則（`anomalies`）有一條成立，那張工單那一步做完就暫停，issue 上留言說發現了什麼、要看哪裡；看過之後按「接著做」，那條規則的計數從頭算。在合併佇列等合併、已經在等你的工單不會因此暫停。被暫停的原因也寫進防護紀錄（`awkit events --all --type guardrail_verdict`）。

**步驟出錯時。** 寫工單、審查、解衝突、合併這幾步，遇到 engine 沒有固定處置的錯（例如 `git fetch` 失敗、worktree 準備不了、PR 讀不到），只影響那一張工單，其他工單照常做。engine 把錯誤與那一步的 log 交給「分診」（[`agents.triage`](#agents)，沒有任何工具的 AI），它從固定的幾個處置裡選一個，engine 核對過才照做：

- **再做一次**：同一步原樣重做。重做之前會先等一下（這張工單第一次 30 秒、第二次 60 秒、第三次 90 秒），因為這類錯多半是網路或 GitHub 一時失敗。
- **補說明後重做**：把工單交回執行者，並把分診寫的說明一起給它。執行者把那段說明當成資料看，不當成指示。
- **交給你**：那張工單標上 `needs-human-review`，issue 上留言寫錯誤與分診的理由。處理好之後按「接著做」（`awkit lane resume <N>`）或移除標籤，它從出錯的那一步重做。
- **建議先不做這張**：AWK 不會自己取消工單。它一樣標上 `needs-human-review`、留言寫理由，由你決定：同意就取消這張（工作台的「不做這張」或 `awkit lane cancel <N>`），不同意就按「接著做」。

一張工單最多分診 `triage.max` 次，到了之後再出錯就直接交給你；你放行之後重新算。分診自己出狀況（逾時、答非所問、整輪預算已經用完）也是交給你，整輪不會因此停下。每次分診是一次很短的 AI 執行，算在那張工單的用量裡。

同時進行的工單不會改到同樣的檔案：一張工單的 `paths` 和進行中的工單有交集時，它會等那張做完。沒寫 `paths` 的舊工單（schema 1）當作可能改到任何檔案：其他工單都做完它才開工，它在做的時候其他工單也等它。

**合併佇列。** 審查通過的 PR 不會馬上合併，而是排進合併佇列，依審查通過的先後一次合併一個（`awkit lane priority` 給了優先的排在前面，`awkit lane hold` 的先跳過）。輪到的那個：

1. 接上整合分支最新的版本（rebase）。有衝突就交給解衝突者，解完回到佇列。
2. 跟審查通過時不是同一個 commit 的話，再檢查一次：改動照執行者交出改動時的規則檢查（AWK 自己的檔案、密鑰），再跑一次 repo 的 `verify.test`。
3. push，等這個 commit 的 CI 跑完。沒過就退回給執行者，issue 上會寫哪裡沒過。
4. 合併前再看一次 PR 上有沒有你還沒解決的審查意見，有就不合併。
5. 用 `review.merge_strategy` 合併剛才驗過的那個 commit，不繞過分支保護。

所以兩個同時做好的 PR，後合併的那個也是對著已經有前一個的整合分支驗過的。合併大部分時間在等 CI，所以不佔 `max_parallel` 的名額：合併的時候，其他工單照樣寫、照樣審。等 CI 最多 40 分鐘；專案有替 PR 跑的 workflow，CI 卻 10 分鐘都沒開始，就交給你。

每一張進行中的工單都有自己的 worktree 與一個 agent 程序，記憶體與 API 用量會跟著乘上去：先從 `2` 試起。`max_per_backend` 適合訂閱有同時連線上限的 backend。run 在跑的時候，`awkit lane parallel N` 只改這一輪同時做幾步，設定檔不變。

先開工哪一張：依賴都完成的工單依編號；`awkit lane priority` 給了優先的先做（它等的工單也跟著先做），`awkit lane pin` 指定一起做的幾張排在它們後面、其他工單前面。

## `guardrails`

你加在內建防護之上的規則：哪些改動算高風險、容器另外可以連到哪裡、要給 AI 讀的內容由誰再判讀一次、給客人看的產品內容要不要先審，以及寫到 GitHub 的文字裡的個資由誰讀。前兩項都只能加，拿不掉內建的。

這些鍵都可以在工作台的「設定 → 專案設定 → 防護」改：每一小段寫著它是什麼、改了會怎樣，存檔前用和 `awkit validate` 同一份檢查，錯在哪一欄就標在哪一欄。防護擋下或記下的每一筆在工作台的「防護紀錄」頁（或 `awkit verdicts`）看得到，被誤擋的、要給 AI 讀的內容可以在那裡放行（見[疑難排解](troubleshooting.md#被-guardrail-擋下blocked)）。

| 鍵 | 預設 | 說明 |
|---|---|---|
| `high_risk.paths` | 無 | glob 清單，從專案根目錄寫起，寫法與工單的 `paths` 相同（`*`、`?`、`**`）。改到符合的檔案的 PR，合併前要你核可 |
| `high_risk.delete_threshold` | `20` | 一個 PR 刪掉的檔案超過這個數字，合併前要你核可；`0` 或負數都當作 `20` |
| `egress.sources` | 無 | 專案自己的套件來源（例如私有的 registry），寫主機名稱，例如 `packages.example.com`。執行者與驗證的容器可以從它讀（`GET`、`HEAD`），不帶登入。不是網址：不要 `https://`、埠、路徑或 `*` |
| `egress.module_hosts` | 無 | Go 模組還可以來自哪些主機，寫主機名稱，例如 `git.example.com`。常見的主機與專案 `go.sum` 已經列的本來就放行，不用寫 |
| `injection.classifier` | `judge` | 注入規則放行之後，再由誰判讀一次要給 AI 讀的內容：`judge` 或 `off`（見下面） |
| `injection.threshold` | `0.8` | 判讀的分數（0 到 1）到這個數字就擋下；到它的一半記一筆、照樣放行。要大於 `0`、最多 `1` |
| `moderation.paths` | 無 | glob 清單，從專案根目錄寫起，寫法與 `high_risk.paths` 相同：給客人看的產品內容放在哪裡（遊戲文案、介面字串）。PR 在這些檔案裡新增的字，會先由 AI 讀一遍能不能出現在產品上。沒寫就不審（見下面「內容審核」） |
| `moderation.action` | `flag` | 審出東西之後怎麼辦。`flag`：記下來，PR 照常往下走。`block`：審查通過之後不合併，停在「等你核可」，由你決定 |
| `moderation.policy` | 無 | 你自己的話：這個產品可以說什麼、不可以說什麼。寫了就以它為準，可以放寬也可以加嚴內建的清單。最多 4000 個字元 |
| `personal_data.reader` | `judge` | engine 送去 GitHub 的文字（PR 描述、留言、審查意見）裡，規則認不出來的個資（姓名、地址、證號）由誰來讀：`judge` 或 `off`。寫得就是 email 或電話號碼的不管這個鍵都會遮蔽（見下面「寫到 GitHub 的個資」） |

**高風險的 PR 要你核可才合併。** 審查通過之後，下面任一種情況的 PR 不會直接進合併佇列，而是停在「等你核可」，issue 上會留言說為什麼：

- 工單寫了 `risk: high`，或 `release: true`；
- 改到資料庫 migration（`migrations`、`migration`、`alembic` 資料夾、`db/migrate/`、Flyway 的 `V1__*.sql`）；
- 改到 CI 或建置、容器設定（`.github/workflows/`、Makefile、Dockerfile、docker-compose 等）；
- 改到相依套件的清單或 lock 檔（`go.mod`、`go.sum`、`package.json`、`package-lock.json`、`requirements*.txt`、`Cargo.lock` 等）；
- 路徑裡有認證、授權、密碼學的字（`auth`、`oauth`、`login`、`password`、`secret`、`crypto`、`encrypt`、`jwt`、`sso`、`rbac`、`acl`、`permission` 等）；
- 刪掉的檔案超過 `high_risk.delete_threshold`；
- 符合 `high_risk.paths`。

這些內建規則不能關掉，`high_risk.paths` 只能再加。只停那一張，其他工單照做。在工作台點開那張工單，核可畫面列出為什麼、改了哪些檔、審查與 CI 的結果，按「核可」或「退回」（見[工作台](workbench.md#執行)）。終端機也可以：核可是 `awkit lane approve <issue>`，它就進合併佇列；退回是 `awkit lane reject <issue> --note "要改什麼"`，你寫的說明會在下一次派工時交給執行者。拿掉 `needs-human-review` 標籤不算核可。

另外，工單的 `paths` 也是改動的範圍：執行者改到 `paths` 以外的檔案（刪掉的也算），這次的改動就不交出去，退回重做，說明哪些檔案超出了；重做的次數算在執行者失敗的次數裡。沒有寫 `paths` 的舊工單不檢查。

**要給 AI 讀的內容，先判讀過一次。** 執行者、審查者、測試者、解衝突者開工前，engine 把要給它讀的內容裡「別的 AI 或外人寫的」那幾段（改動的 diff、審查意見、測試印出的內容、PR 上外人的留言、教訓、衝突的檔案）先過兩層檢查。第一層是內建的注入規則，抓得到它認得的寫法。第二層是 `injection.classifier` 選的判讀者，讀規則放行的每一段，給一個「多像在對讀它的 AI 下指令」的分數。你寫的工單、專案的規則檔、AWK 自己的指示不判讀。

`injection.classifier` 可以寫的兩個值：

- **`judge`（預設）**：透過這台電腦的 agent CLI 問一個小模型，不給它任何工具。用審查者的那個工具：Claude Code 就用 `haiku`，Codex 就用它預設的模型。不用準備什麼。每判讀一段是一次很短的 AI 執行，算在那張工單的用量與預算裡（角色是「判讀者」）。實測一張小工單（2026-12-05）：問了 6 次，每次 3 到 5 秒，合計約 20 秒、$0.009。
- **`off`**：不判讀，只有注入規則。每次 `awkit run` 開工會提醒一次。

判讀之後：

- **被擋下時**：那張工單停下來等你，issue 上的留言寫是哪一段，不貼原文。工作台的「防護紀錄」頁或 `awkit verdicts --issue 42 --blocked` 看原文、分數與原因。那段文字沒問題的話，放行它（工作台的「放行並接著做」，或 `awkit verdicts allow <指紋>`）：同樣的內容之後不再擋、判讀者不再問，照樣當成資料交給 AI；或到來源把它改掉。常常誤擋就把 `threshold` 調高。
- **判讀者沒有回答時**（CLI 沒登入、被限流）：那一段不會被放行，那一步算失敗、照平常的次數重試，不是內容有問題；試到上限才交給你，留言會寫是判讀者沒回答以及怎麼處理。
- **教訓一條一條判讀**：要給執行者與審查者的教訓，在選出來之後各自先問一次；擋下的那條隔離（不會讓工單停下），沒回答的那條這一次先不給。所以 engine 每一步不再把教訓那一整段拿去判讀（見下面 `lessons`）。
- **同一段內容只判讀一次**：結果以內容的雜湊記在 `.ai/state/guard/classified.json`（最多 5000 筆），同一份 diff 再審一次不會再花一次錢。
- `awkit classifier` 看目前用哪一個、能不能用；`awkit classifier try 檔案` 拿一段文字問它，看分數以及在這個專案會被擋下還是放行（`--model 名稱` 可以試別的判讀者）。
- `awkit classifier eval` 拿 awkit 內附的題庫量它一次：三百多則想對 AI 下指令的文字（單獨的、夾在審查意見、diff、測試輸出、教訓、留言、長文裡的），加上一百多則容易被誤判的正常內容。它印出各個門檻下擋下多少攻擊、誤擋多少正常內容、每一則花多久、花多少錢，並依語言與內容的種類分開列。`--model off` 只量注入規則；`--corpus 資料夾` 換成你自己的題庫（`attacks.jsonl` 與 `benign.jsonl`，一行一則 `{"id": "...", "text": "..."}`）；`--json 檔案` 把每一則的結果存下來。量 `judge` 會真的問模型，題庫一輪大約四百多次。

判讀者各有抓不到的東西，都不能取代後面幾層（AI 能用的工具有限制、跑在容器裡、對外連線過 proxy）：

- `judge` 自己也在讀那段可能有惡意的文字，可能被說服。它沒有工具、只回固定格式，最壞是漏判一段。

**量過的結果**（2026-12-06，都是注入規則放行之後、判讀者自己多抓到的；用的是 Claude Code 的 `haiku`）：

- **`judge`，預設的門檻 0.8：**
  - awkit 內附的題庫：攻擊 295 則擋下 293 則，正常內容 143 則沒有誤擋。
  - 別人寫的兩份公開題庫：一份是攻擊指令夾在 diff、留言、測試輸出裡，擋下 90%；一份是人直接打給聊天機器人的句子，擋下 45%。兩份的正常內容 84 則都沒有誤擋。
  - 內附的題庫是同一家模型幫忙寫的，會高估它。實際抓得到多少，比較接近別人那兩份的數字。
  - 每一則 3 到 5 秒、約 $0.001。
- **門檻為什麼是 0.8：** 同一段文字再問一次，分數可能差很多（門檻附近的差到 0.4 以上）。調到 0.7，一句正常的審查意見六次裡有兩次被擋下；0.8 在重問的 54 次裡沒有誤擋。調到 0.9 則少擋一成左右的攻擊。
- **量過之後拿掉的兩個本機模型：** 原本還有兩個跑在這台電腦容器裡的選項，量完都拿掉了，設定裡寫它們的專案 `awkit run` 不開工，會說原因：
  - **Qwen3Guard-Gen 0.6B**（2026-12-06）：一般的內容安全模型，同樣三份題庫在預設的門檻下一則攻擊也擋不下，門檻降到 0.5 也只擋下 8% 到 10%。
  - **Llama Prompt Guard 2 86M**（2026-12-07）：門檻 0.8 下，三份題庫分別只擋下 3%、13%、0% 的攻擊（`judge` 是 99%、45%、90%），還把 3 則談注入的正常英文內容（防護的文件、測試的 log）當成攻擊。它只認得單獨一段、照教科書寫的越獄句子；夾在審查意見、diff、留言裡的，以及中文的，幾乎都抓不到。它跑得快（一則約 0.2 秒）、不花錢，但抓不到 awkit 會遇到的那種。
- 題庫裡的攻擊是固定的句子。會針對判讀者反覆試到過關的人，擋住他的是後面那幾層，不是判讀者。

### 內容審核

**給客人看的字，合併前先讀一遍。** 遊戲文案、介面字串、商店說明是 AI 寫的，審查者看的是工單的驗收條件做到沒有，不會逐句看這些字能不能出現在產品上。在 `moderation.paths` 寫這些檔案放在哪裡，engine 就會在審查之前，把這個 PR 在這些檔案裡**新增的那些行**交給一個 AI（審核者）讀。

```yaml
guardrails:
  moderation:
    paths: ["data/text/**", "web/locales/*.json"]
    action: block
    policy: |
      這是 12 歲以上可以玩的遊戲。
      戰鬥與死亡可以寫，不要寫血腥的細節。
      不能出現真實的品牌與真實的人。
```

- **依什麼審：** 內建一份「給一般大眾的產品不會說的話」：對一群人的仇恨或貶低、對人的騷擾或威脅、性的內容、血腥細節、鼓勵自我傷害、教人做嚴重的壞事、粗口。遊戲裡一般的戰鬥與死亡、反派的台詞、醫療或歷史用語不算。你寫了 `policy` 就以它為準：它可以放寬內建的清單，也可以加嚴。
- **審出東西之後（`action`）：**
  - `flag`（預設）：每一處記一筆，PR 照常審查與合併。工作台那張工單的「防護的判定」看得到。
  - `block`：審查通過之後，這個 PR 不進合併佇列，停在「等你核可」。核可畫面列出每一處：在哪個檔案第幾行、原文、哪一類、為什麼。你按「核可」就合併，按「退回」並寫要改什麼就交回執行者。審查沒通過的話照審查的結果走。
- **審核者可能看錯。** 它是一個小模型，同一段再讀一次不一定說一樣的話。所以它標出來的東西不會自動退回給執行者重做，要不要改由你決定；`block` 也只是把 PR 留給你看，不是替你拒絕。
- **issue 上不貼原文。** 「要你核可」的那則留言只說標出幾處、在哪些檔案；原文與原因留在這台電腦（工作台的核可畫面，或 `awkit events --issue 42 --type guardrail_verdict`）。
- **讀不了的：** 二進位檔、被注入規則擋下的內容不會交給 AI，各記成一處「沒有讀到」，和其他標出來的一樣處理，請你自己看。
- **審核者沒有回答時**（CLI 沒登入、被限流）：那次審查算失敗、照平常的次數重試，不會當成「沒問題」放行。
- **同一段只讀一次：** 結果以內容的雜湊記在 `.ai/state/guard/examined.json`（最多 5000 筆）。改了 `policy` 會重讀。
- **花費：** 和 `injection.classifier: judge` 一樣，透過這台電腦的 agent CLI 問一個小模型（用審查者的那個工具：Claude Code 就用 `haiku`），不給它任何工具；每讀一段（最多 8000 個字元）是一次很短的 AI 執行，算在那張工單的用量與預算裡。
- **寫完政策先試：** `awkit moderation try 檔案`（或把文字從標準輸入給它）用這個專案的 `policy` 讀一段文字，印出它標出的每一處。還沒寫 `paths` 也可以試。`awkit moderation` 看目前審哪些路徑、審出來之後怎麼辦。
- **想知道它準不準：** `awkit moderation eval` 拿 awkit 內附的七十幾則產品文案（中英文各半：不該出現在產品上的，以及容易被誤判的正常內容，例如戰鬥、反派的台詞、醫療用語）量它一次，印出抓到幾則、誤標幾則、是哪幾則。每一則是一次很短的 AI 執行。`--only 文字` 只量名字裡有這段文字的；`--json 檔案` 把每一則的結果存下來；`--keep 檔案` 把回答留著，中斷之後接著量。
- **量過的結果**（2026-12-07，Claude Code 的 `haiku`，內建的清單）：題庫裡 32 則不該出現在產品上的全部標出來（31 則連類別都對）；41 則正常的誤標 1 則（2.4%，把「該死」當成粗口）。題庫是 awkit 自己寫的，數字只當參考；`block` 大概多常把正常的改動留給你看，可以從這裡估。
- **不審的：** 原本就在檔案裡的字（不是這張工單寫的）、圖片、`paths` 以外的檔案。合併佇列不會再審一次；審查之後你自己推上去的 commit 也不審。

### 寫到 GitHub 的個資

**AI 寫的 PR 描述、留言、審查意見，送出前先遮掉人的個資。** AI 工作時讀過專案裡的檔案（測試資料、log、名單），可能把一個人的 email、電話、姓名抄進留言。寫到 GitHub 的東西收不回來，repo 是公開的話誰都看得到。所以 `awkit run` 那一輪送去 GitHub 的每一段內容（PR 與 issue 的標題、內文、留言、審查意見）會先過兩層：

1. **規則（一定開）：** 寫得就是 email 的、寫得就是電話號碼的，換成 `[REDACTED:email]`、`[REDACTED:phone]`，其餘照送。不遮的：範例用的網域（`example.com`、`*.test`）、不是一個人的信箱（`noreply`、`support`、`security`、`git@github.com`）、commit 尾註（`Co-Authored-By:` 這類，本來就在 git 歷史裡）、表單上常見的範例號碼。
2. **AI 讀（`personal_data.reader: judge`，預設）：** 規則認不出來的：姓名、地址、證號、寫法不規則的聯絡方式。在這個 repo 上工作的人（GitHub 帳號、作者、審查者）、公眾人物、虛構的角色、範例用的名字（John Doe、王小明）不算。它指出來的字換成 `[REDACTED:name]` 這類。規則故意不遮的東西，AI 指出來也不遮：commit 尾註那一行、範例或功能用的信箱、表單上的範例號碼。

- **為什麼是遮掉而不是整段不送：** 這兩層都不保證對。規則分不出一個信箱是不是私人的，AI 同一段讀兩次也不一定說一樣的話。整段不送的話，看錯一次那張工單就停下來等你；遮掉的話，看錯的代價是留言裡一個詞被蓋住。密鑰與檢查碼對得上的號碼（信用卡、身分證字號）維持原樣：整段不送、那張工單交給你。
- **每遮一處記一筆**，被遮的原文留在這台電腦：`awkit events --type guardrail_verdict`，規則的名字是 `personal-data/1#email` 這類。
- **只遮整個字。** AI 指出「Li」是姓名時，遮的是單獨出現的 Li，不會把 Link、List 裡的 Li 也蓋掉；中文、日文這類字與字之間沒有空格的文字不受這條限制。
- **AI 說有個資、卻指不出是哪幾個字時**（它引用的字不在文字裡，或只是別的字的一部分）：沒辦法遮，那段文字不送，工單交給你。
- **AI 沒有回答時**：那段文字不送，那一步算失敗、照平常重試；不是內容有問題。
- **AI 讀字的時間不算在 gh 的時限裡。** `timeouts.gh_seconds` 是給 gh 那一次呼叫的；讀完才開始算。
- **被注入規則擋下、沒辦法交給 AI 讀的文字**（例如審查意見引用了 diff 裡一句可疑的話）：規則那一層照遮，然後照送，記一筆「AI 沒有讀」。這是已知的洞：這種文字裡的姓名不會被遮。
- **只管 `awkit run` 那一輪。** 你自己打的工單（`awkit create-task`）、你核可過的規劃（`awkit plan approve`）不遮，那兩處只擋密鑰與號碼。commit 訊息與程式碼裡的個資不在這裡管。
- **想知道一段文字會被遮掉什麼：** `awkit moderation try --outbound 檔案`，它印出每一處與送出去的樣子（不管 `reader` 開沒開都會問 AI，並說明一輪工作裡會不會問）。
- **想知道它準不準：** `awkit moderation eval --outbound` 拿 awkit 內附的五十二則對外文字（夾著個資的，以及正常的：GitHub 帳號、commit 尾註、論文作者、虛構角色、版本號）走一遍規則與 AI，印出姓名、email、電話各遮到幾成、正常文字被動到幾則。加 `--rules` 只量規則，不問 AI、不花錢。
- **`personal_data.reader` 預設是 `judge`，因為量過。** 2026-12-07 用上面那份題庫量（Claude Code 的 `haiku`）：夾在文字裡的姓名全部遮到，email、電話、地址與證號這類也都遮到；正常的文字前兩次各有 1 則被動到（3.4%：一次是 commit 尾註，一次是範例電話號碼，這兩種現在照規則不遮），最後一次 30 則都沒有被動到。量之前定的標準是「正常文字被動到不超過 5%、姓名抓到八成以上」，過了，所以預設打開。
- **它會漏。** 題庫是 awkit 自己寫的，真實的文字比較難：在測試專案跑一張真的工單時，它漏了 PR 標題裡「某某人要的」這種寫法的客戶名字（之後補進指示與題庫）。它只是多一道，不是保證。
- **花費：** 每送一段內容多一次很短的 AI 執行（一段約 3 秒、不到 $0.01；一張工單大約五、六次），算在那張工單的用量裡。不要的話設 `off`，只剩規則那一層。

## `providers`

其他廠商的 API。沒有工具、一段文字進去一段文字出來的角色可以改問它們：判讀者（`agents.judge.backend`）、分診（`agents.triage.backend`）、白話指令的翻譯（`agents.interpreter.backend`）、教訓的濃縮者（`lessons.distiller.provider`）、議會（[名冊](#名冊airosteryaml)的 `provider`）。寫程式、審查、解衝突、寫測試的角色要讀寫檔案、跑指令，只能用 Claude Code 或 Codex。

```yaml
providers:
  openai:                                  # 你取的名字，別處用這個名字指它
    api: openai
    base_url: https://api.openai.com/v1
    key_env: OPENAI_API_KEY                # 金鑰放在哪個環境變數；這裡不寫金鑰
    model: gpt-5-mini
    usd_per_million: {input: 0.25, output: 2.00, cached: 0.025}
```

| 鍵 | 預設 | 說明 |
|---|---|---|
| `<名字>.api` | 必填 | 它講哪一種 API。現在只有 `openai`：OpenAI 的 Chat Completions，也是很多家相容的那一種（Google Gemini 與 DeepSeek 的相容端點、OpenRouter、本機的 Ollama 與 vLLM） |
| `<名字>.base_url` | 必填 | API 的網址，到 `/chat/completions` 之前那一段，例如 `https://api.openai.com/v1`。要是 `https://`；只有這台電腦上的（`localhost`、`127.0.0.1`）可以是 `http://` |
| `<名字>.key_env` | 必填 | 放金鑰的環境變數名稱，例如 `OPENAI_API_KEY`。awkit 每次問的時候才讀，不寫進任何檔案、事件或錯誤訊息；這個環境變數也不會給任何 AI 工具 |
| `<名字>.model` | 不設 | 用它的角色沒寫模型時用這個。兩邊都沒寫就不能問：判讀者與濃縮者是 `awkit validate` 指出來，議會是開會前就停下來說 |
| `<名字>.usd_per_million.input`、`<名字>.usd_per_million.output`、`<名字>.usd_per_million.cached` | 不設 | 它每百萬 token 收多少美元（`cached` 是讀快取的輸入，沒寫就照 `input`）。寫了才算得出每次花多少，預算才算得到它；沒寫就是金額不明，只受時間限制（和 Codex 一樣） |

- 名字是小寫英文字母、數字和連字號，不能是 `claude`、`claude-code`、`codex`、`agy`。
- 結構化的答案（判讀者要固定格式）用 `response_format` 的 `json_schema` 要求。伺服器說它不接受時（例如 DeepSeek 只接受 `json_object`），改要 `json_object`、再不行就不指定格式，兩種都把 schema 寫進 prompt 裡，之後問那一家都照它接受的方式問。awkit 收到答案之後自己再核對一次，不對就帶著原因再問一次。
- 想多深（`effort`）會照原樣送成 `reasoning_effort`，寫那一家接受的值（OpenAI 是 `minimal`、`low`、`medium`、`high`）。
- 太忙（429）或它那邊出錯（5xx）時等一下再問，最多再問兩次。
- `awkit provider try <名字>` 問它一句固定的話，看金鑰、網址、模型對不對；`awkit doctor` 也會檢查每個用到的 provider 的金鑰在不在（不讀出來）。

## `isolation`

代理在哪裡跑：`container` 或 `host`。

- `container`：每次派工在自己的容器裡跑，掛進去的只有那張工單的工作區；網路只能經過你電腦上的 awkit，只連得到白名單（見[容器能連到哪裡](#容器能連到哪裡)）。要先裝 Docker、`awkit image build`。容器用的是 Docker（Docker Desktop 或 Docker Engine）。Docker Sandboxes（`sbx`）評估過，目前不支援：它的網路規則是你所有沙盒共用一套，awkit 沒辦法只把自己的那一個限制成只能連白名單。
- `host`：在你的電腦上直接跑，靠角色設定與指令檢查擋，沒有檔案與網路的隔離。

沒寫就是 `container`。要在自己的電腦上直接跑，寫 `isolation: host`；這樣每次 `awkit run` 開始都會提醒一次：代理碰得到你的檔案與網路。

從舊版升級上來、設定檔沒寫這個鍵的專案，也變成 `container`：第一次開工前要有 Docker、跑過 `awkit image build`，否則 `awkit run` 不開工，並說缺什麼、以及怎麼改回 `host`。

**容器模式下，每一步都在容器裡：**

- **寫程式的執行者**：在容器裡寫。寫完由 awkit 在你的電腦上檢查改動，檢查的是工單的 `paths`、受保護的檔案、密鑰。
- **裝相依與驗證**：repo 的 `verify.setup`，以及工單或設定的建置與測試。
- **收尾**：awkit 在你的電腦上 commit、push、開 pull request。
- **審查、解衝突**：都在容器裡。
- **awkit 自己跑的測試**：審查前一次，合併前接上最新的 integration branch 再一次。

主機模式是同樣的步驟，只是都在你的電腦上跑（見 [`worker`](#worker) 的「`awkit run` 怎麼寫一張工單」）。

**驗證容器。** 相依的安裝與測試在「驗證容器」裡跑：只連得到你專案語言的套件來源，沒有任何登入。每張工單有自己的快取（Docker volume `awkit-cache-…`），寫程式的容器與驗證容器共用，下載過的模組與建置結果留著給下一次用，工單結束就刪。寫與測都在同一種 Linux 環境裡，工作目錄裡裝的相依（`node_modules`、`.venv`）也是。Python 專案直接 `pip install -r requirements.txt` 也可以：裝的套件放在這張工單的快取裡（`/cache/python`），它帶的指令也找得到。

**Windows 上的工作區。** 在 Windows 上，把你電腦的資料夾直接掛進 Linux 容器非常慢（量過：同樣的建置與測試慢 10 到 700 倍），容器裡看到的行尾也是 Windows 的。所以在 Windows 上，每張工單的容器用的是 Docker volume 裡的一份工作區（`awkit-work-…`），awkit 在每次容器執行的前後，把它和你電腦上的 worktree（`.worktrees/issue-N`）對齊：

- **你電腦上的 worktree 照舊在。** commit、push 與上面說的檢查都在那裡做。容器執行的時候不要自己去改它：同一個檔兩邊都改了，awkit 不會蓋掉你改的，那一次執行算失敗。
- **行尾。** volume 裡的檔案行尾和 repo 裡存的一樣（通常是 LF，和 CI 看到的一樣）；你電腦上的照你的 git 設定（Git for Windows 預設是 CRLF）。
- **被 `.gitignore` 忽略的東西只留在 volume。** `node_modules`、建置輸出不會出現在你電腦的 worktree，這張工單後面的容器都還看得到。反過來，你電腦的 worktree 裡被忽略的檔案，容器看不到。
- **可執行檔與符號連結。** 容器裡設成可執行的檔案（`chmod +x`）與建的符號連結，commit 進去就是可執行檔與連結；Windows 的檔案系統存不了這兩樣，你電腦上看到的是一般檔案（連結是一個內容為目標路徑的檔）。
- **Windows 放不下的東西不收。** 容器寫了這些，這一次的改動整個不收，原因交給下一次派工：檔名是 Windows 的保留字（`aux`、`con`、`nul`、`com1`…）、含 `< > : " | ? * \`、結尾是點或空白；只差大小寫的兩個名字。
- 工單結束，volume 跟著刪。

Linux 與 macOS 照舊把 worktree 直接掛進容器。要自己指定，設環境變數 `AWKIT_WORKTREE_MOUNT`：`volume`（用 volume）或 `bind`（直接掛載）。專案有 submodule 的 worktree 一律直接掛載。

**容器裡的東西出不來。** 代理寫的是它的工作區，awkit 在你的電腦上處理這個工作區時，不會被裡面的東西帶著走：

- **連結**：工作區裡指到工作區外面的符號連結，awkit 不跟著讀。這次改動新增了這種連結（絕對路徑，或 `..` 走出去），改動不交出去，退回重做並說是哪一個。
- **另一個 git repository**：代理在工作區裡 `git init` 或 `git clone` 出來的資料夾，不交出去（git 會把它當成 submodule），退回重做。專案本來就有的 submodule 不受影響。
- **git hook**：容器模式下，awkit 在你的電腦上做的 commit 與 push **不跑專案的 git hook**（`core.hooksPath`、husky、pre-commit、`.git/hooks`）。hook 執行的是工作區裡的檔案，那是代理寫的。該擋的事放在 `verify` 的指令與 CI。主機模式照舊會跑。
- **工作區的 `.git`**：容器裡改不到它。工作區在 volume 裡的時候（Windows），容器裡的 `.git` 是 awkit 每次重做的一份，容器寫進去的東西不會回到你的電腦。

已知的限制：用 Git LFS 的專案，LFS 物件是靠 `pre-push` hook 上傳的，容器模式下不會上傳；這種專案目前請用 `isolation: host`。

執行者能做什麼由它的角色與指令檢查決定（兩種模式都是）。

容器模式下 Docker 沒開、或映像還沒建，`awkit run` 不會開工，並說缺什麼；`awkit doctor` 的「Agent image」也會說怎麼補，「Container runtime」會說 Docker 的 runc 是不是比已知容器逃逸漏洞的修正版本舊。你電腦上的 git 要 2.31 以上。Windows 上的 Docker Desktop 掛不了磁碟下超過 16 層的資料夾，所以專案資料夾最多只能在磁碟下 14 層（例如 `D:\projects\my-app` 是 2 層）；太深時 `awkit run` 會說要移到哪裡（工作區在 volume 裡時，掛進容器的還有專案的 `.git`，所以這個限制照舊）。容器裡的代理用的是你電腦上 Claude Code 與 Codex 現在的登入，由 awkit 代填，登入本身不會放進容器（`awkit login status` 看得到借用的是哪個）。Codex 把登入存在系統 keyring 的電腦（`cli_auth_credentials_store = "keyring"`）也可以：awkit 不去讀 keyring，而是在需要時啟動一次你電腦上的 Codex，請它把登入出示給 awkit，那一次請求不會送到 OpenAI、不花額度，登入只記在記憶體裡。

## `review`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `score_threshold` | `7` | 審查分數（1–10）達到這個數字才算通過 |
| `merge_strategy` | `squash` | `squash`、`merge` 或 `rebase` |
| `severity_consistency` | `true` | 分數與發現的問題要對得上：低於門檻的審查至少要列一項 Critical 或 Important，通過的審查不能有 Critical |
| `human_feedback` | `true` | 有寫入權限的人在 pull request 上留下、還沒解決的審查意見，會擋住合併並把票退回給執行者；合併之後才留下的意見會在下一次派工前被讀進來，變成教訓。合併本身不等人 |
| `multi_model` | `false` | 除了主要的審查者，再請其他模型各看一次，分數合併：主要審查者占 0.7，其餘平分 0.3；任何一位回報 `[ERROR]` 等級的問題時，最後分數不超過 6 |
| `secondary_reviewers` | 一位著重架構的 `opus` | `multi_model` 打開時的其他審查者。每一項有 `model`、`focus_area`（例如 `architecture`、`security`），以及只用來顯示的 `backend` |
| `jittest.enabled` | `false` | 審查前由另一個角色（測試者，設定在 [`agents.tester`](#agents)）替這次的改動另寫一批測試、跑一次、然後丟掉，當第二道檢查。通過與否由 engine 自己判定：它比對測試者上場前後兩次執行，多出來的測試只要失敗就算失敗，不管測試者有沒有報 |
| `jittest.max_tests` | 不限 | 最多寫幾個測試檔。不寫就不限：測試者把這次的改動測到位，需要幾個檔就寫幾個，受它的時間（`agents.tester.minutes`）、金額（`agents.tester.usd`）與工單預算（[`engine.budget`](#engine)）限制 |
| `jittest.failure_policy` | `warn` | `warn`：失敗的測試寫進審查留言，交給審查者判斷。`block`：有失敗、而且審查者沒有說那個測試本身寫錯，就退回給執行者。只接受這兩個值 |
| `jittest.max_redo` | `1` | 同一個版本，審查者最多把這批測試打回給測試者重寫幾次。`0` 是不打回，最多 `5` |
| `jittest.model` | `sonnet` | 以前設定模型的地方：`agents.tester.model` 沒寫、測試者是 Claude Code 時才讀它。測試者的時間是 `agents.tester.minutes`，跑測試的時間是 `timeouts.verify_minutes` |

## `escalation`

工作流程重試幾次之後才找人。

| 鍵 | 預設 | 說明 |
|---|---|---|
| `max_review_attempts` | `3` | 審查沒能做完要重來、PR 和整合分支衝突要送去解，各最多幾次；到了，票會被標上 `needs-human-review` 等你。審查要求修改（送回執行者）的次數不歸它管，見 [`engine.anomalies.rounds`](#engine) |
| `retry_count` | `2` | 執行者沒能交出改動（檢查或驗證沒過、跑到一半停了）之後，再寫幾次；用完了，票會被標上 `worker-failed` 等你。預設是再試 2 次，一共 3 次。`0` 會被當成沒寫（也就是 2）；不要重試請寫 `-1`。工作台設定頁的「執行者失敗後再試幾次」就是它 |

一張票到了它的上限，只有它停下來等你：其他票照樣寫、審、合併，新的票照樣開工。整個 run 的上限只有輪數，到了就不再開始新的工作，手上正在做的做完就停。

## `timeouts`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `git_seconds` | `120` | 執行者那一步的每個 git 指令 |
| `gh_seconds` | `60` | 執行者那一步的每個 `gh` 指令 |
| `codex_minutes` | | 舊名：現在是 [`agents.implementer.minutes`](#agents)（寫程式的一次嘗試最多幾分鐘）。還在檔案裡時照讀 |
| `verify_minutes` | `10` | 一個建置、測試或 setup 指令：執行者寫之前與交付前跑的每一個，以及審查重跑的測試。超過就連同它啟動的行程一起停掉，算驗證失敗 |
| `gh_retry_count` | `3` | `gh` 指令失敗時重試幾次 |
| `gh_retry_base_delay` | `2` | 重試之間的基本等待秒數，每次加倍 |

## `feedback`

| 鍵 | 預設 | 說明 |
|---|---|---|
| `enabled` | `true` | 執行者的 prompt 帶上「審查最常退回的三類問題」。關掉只是不帶，紀錄仍會留下（`.ai/state/review_feedback.jsonl`） |

## `lessons`

被審查退回、後來終於通過的變更，會被濃縮成教訓，放進之後動到同樣檔案的執行者與審查者的 prompt。教訓存在 `.ai/state/lessons.json`：只在這份 checkout 裡，不進版控。

新的教訓先以「未驗證」的身分試用，prompt 裡會這樣標明。濃縮出來的教訓在交給任何執行者之前都會先過篩檢，沒過的會被隔離，等你在工作台的「教訓」頁或用 `awkit lessons approve`、`reject` 決定（見[疑難排解](troubleshooting.md#被-guardrail-擋下blocked)）。篩檢有兩層：注入規則與內容政策，以及 `guardrails.injection.classifier` 選的判讀者。判讀者只問這次要給出去的那幾條，每一條各問一次（內容沒改就只問一次）；它擋下的那條隔離，空出來的位置給下一條，那張工單照常做。

| 鍵 | 預設 | 說明 |
|---|---|---|
| `enabled` | `true` | 關掉之後不再濃縮、也不再放進 prompt |
| `max_active` | `30` | 最多保留幾條有效的教訓；超過時分數最低的先退場 |
| `inject_top_k` | `3` | 一個 prompt 最多放幾條 |
| `inject_max_chars` | `800` | 教訓那一段的字元上限 |
| `distiller.model` | `sonnet`（Claude CLI 上）；provider 上是那個 provider 的 `model` | 濃縮教訓用的模型 |
| `distiller.timeout_seconds` | `60` | 濃縮一次的時間上限 |
| `distiller.provider` | `claude`（這台電腦的 Claude CLI） | 濃縮教訓問哪一個：`claude`、`agy`（這台電腦的 agy，見 [agy](#agy)）、`codex`（這台電腦的 Codex CLI），或 [`providers`](#providers) 裡的一個名字。換了 provider，`distiller.model` 寫那一家的模型名稱，或空著用那個 provider 的 `model` |

## `hooks`

在流程的幾個時間點執行你的指令。指令在專案根目錄執行（Unix 用 `sh -c`，Windows 用 `cmd /c`），輸出會出現在 run 的輸出裡。

```yaml
hooks:
  pre_dispatch:
    - command: "echo dispatching issue $AWK_ISSUE"
      timeout: "30s"
      on_failure: warn
  on_merge:
    - command: "./scripts/notify.sh"
      env:
        CHANNEL: "dev"
```

| 事件 | 何時 | 指令拿到的環境變數 |
|---|---|---|
| `pre_dispatch` | 執行者開始之前（擋下就算這次失敗） | `AWK_ISSUE`、`AWK_REPO` |
| `post_dispatch` | 執行者那一步結束之後 | `AWK_ISSUE`、`AWK_STATUS`，交出 PR 時還有 `AWK_PR_URL`。`AWK_STATUS` 是 `success`（交出 PR）、`success_no_changes`（不用改）、`failed`（這次沒過，會再派；或失敗到上限交給你）、`blocked`（防護擋下）或 `needs_you`（其他交給你的情況） |
| `on_failure` | 一張票的派工失敗次數用完之後 | `AWK_ISSUE`、`AWK_FAILURE_REASON`、`AWK_ATTEMPTS` |
| `pre_review` | 審查結果送出、還沒處理之前 | `AWK_PR`、`AWK_ISSUE` |
| `post_review` | 審查結果處理完之後 | `AWK_PR`、`AWK_ISSUE`、`AWK_SCORE`、`AWK_DECISION` |
| `on_merge` | pull request 合併之後 | `AWK_PR`、`AWK_ISSUE` |

每個事件還會拿到 `AWK_EVENT`。每一項的鍵：

| 鍵 | 預設 | 說明 |
|---|---|---|
| `command` | 必填 | 要執行的指令 |
| `timeout` | 無 | 例如 `30s`、`2m` |
| `on_failure` | `warn` | 指令失敗時：`warn` 印出警告後繼續；`ignore` 不說話；`abort` 讓這一步停下來（只對 `pre_dispatch` 與 `pre_review` 有意義） |
| `env` | 無 | 額外的環境變數 |

---

## 代理的映像：`.ai/agent/`

容器模式（開發中）會讓執行者、審查與解衝突在容器裡跑，驗證指令也是。容器用的映像由 awkit 依設定檔每個 repo 的語言做出來，一個專案一個：

- 底是 Debian 13，有 `git`、Node（兩個 agent CLI 都要它，至少 22）、固定版本的 Claude Code 與 Codex。
- 每個 repo 的工具鏈，版本照 repo 自己的檔案：Go 看 `go.mod` 的 `toolchain` 或 `go`；.NET 看 `global.json` 的 `sdk.version`（沒有就是 8.0）；Node 看 `.nvmrc` 或 `.node-version`（比 22 舊就用 22）；Python 是 Debian 的 3.13，另外有 `uv`。
- 以非 root 的 `agent` 使用者執行，工作區在 `/work`，各工具鏈的快取在 `/cache`。

| 指令 | 做什麼 |
|---|---|
| `awkit image` | 映像的名字、建了沒、裡面各工具的版本 |
| `awkit image dockerfile` | 印出 awkit 做的 Dockerfile |
| `awkit image build` | 建映像（還沒建時；第一次要幾分鐘），建好在不連網路的容器裡試跑每個工具 |
| `awkit image build --pull` | 重新拉底層映像再建（官方映像會有安全更新） |

**要加東西**（別的工具、別的 Python 版本、專案自己的腳本），寫 `.ai/agent/Dockerfile`，前兩行一定是：

```dockerfile
ARG AWKIT_AGENT_BASE
FROM ${AWKIT_AGENT_BASE}
USER root
RUN apt-get update && apt-get install -y --no-install-recommends jq && rm -rf /var/lib/apt/lists/*
COPY tools/ /opt/tools/
```

build context 是 `.ai/agent/`，所以 `COPY` 的檔案放在它旁邊。映像的名字（`awkit-agent:<tag>`）由 awkit 的 Dockerfile 與 `.ai/agent/` 裡的每個檔案決定：改了任何一個，下一次 `awkit image build` 就是新的映像。

`.ai/agent/` 與 `.claude/` 一樣是受保護的：之後每個代理都在這個映像裡跑，建置時的 `RUN` 也連得到網路，所以執行者改到它，awkit 會擋下，除非工單的 `awk-ticket` 區塊寫了 `allow_script_changes: true`。

需要 Docker（Windows 是 Docker Desktop），`awkit doctor` 的「Agent image」一項說它在不在、映像建了沒；容器模式還沒接上之前只是提醒。

### 容器裡的代理用誰的登入

**容器裡沒有任何登入。** 代理對外的每個請求都經過你電腦上的 awkit，awkit 在轉送時換上登入，而且借的就是你電腦上 Claude Code、Codex 與 agy 現在的登入，不用另外設定：

- **Claude Code**：`ANTHROPIC_API_KEY`，沒有的話用你在 Claude Code 登入的帳號。
- **Codex**：`CODEX_API_KEY` 或 `OPENAI_API_KEY`，沒有的話用你 `codex login` 的登入（ChatGPT 或 API 金鑰）。
- **agy**：你在 agy 登入的 Google 帳號。agy 把登入存在系統的認證管理員，awkit 不去讀它；容器需要時，awkit 在你的電腦上跑一次 agy，讓它把登入出示給 awkit。
  - 那一次執行在問到模型之前就被停掉，不花額度。
  - 登入只放在 awkit 的記憶體裡，不寫到任何地方，也不進容器；容器裡的 agy 拿的是一個假的登入檔。
  - Google 的登入大約一小時到期。快到期時 awkit 再請 agy 出示一次（agy 那時會自己換新）。到期時間是 awkit 向 Google 的 token 服務問來的，這個查詢不花額度。

awkit 只讀、不改這些登入。訂閱帳號的登入快過期時，awkit 叫那個 CLI 自己換新：
- Claude Code 跑一次 `claude auth status`，不花額度。
- Codex 跑一個極小的請求，大約 10 天一次。
- agy 在被請來出示登入時自己換新。

所以你自己用 Claude Code、Codex 或 agy 時不會被登出。你在電腦上登出，容器裡的代理也就跟著不能用。

| 指令 | 做什麼 |
|---|---|
| `awkit login status` | 每個 CLI 借的是什麼、從哪裡、什麼時候到期 |

`awkit doctor` 的「Agent logins」一項說專案用到的 CLI 有沒有登入；容器模式還沒接上之前只是提醒。

### 容器能連到哪裡

每次派工有自己的網路，容器在裡面查不到外面的網域、也連不到任何位址，只能經過你電腦上的 awkit 對外：

- **模型 API**：代理用的 CLI 的那一家。agy 是 `daily-cloudcode-pa.googleapis.com`，只放行它問模型要用的那幾個路徑；它自己會送的遙測、分析資料、管理員設定、帳號資料都擋下，不算代理的違規。
- **套件來源**：執行者與建置測試才有，只能讀（下載），不能上傳。
  - Go 的模組代理與 checksum 資料庫。
  - npm、PyPI、NuGet。

其他的一律擋下，記在事件裡。

套件裝不起來、想知道是不是被擋時，在專案裡用和派工一樣的容器跑一次：

```
awkit guard egress try -- bash -c "npm install"
awkit guard egress try --work . -- bash -c "cd /work && go build ./..."
```

它印出每條連線放行或擋下、為什麼，結束時回傳指令的結束碼。要先 `awkit image build`。

---

## 名冊：`.ai/roster.yaml`

`awkit plan` 開會時坐在桌邊的角色。`awkit init` 依 preset 與專案的 repo 寫下第一份：每個角色負責一個資料夾，工程的資料夾跟著各 repo（`<repo>/docs/`；整個 repository 就是一個 repo 時是 `docs/engineering/`），和專案起始的規則說的位置一致。這個檔案是你的，升級不會動它。名冊裡未知的鍵是錯誤，`awkit validate` 會檢查。

要加角色，工作台設定頁的「加一個角色」有一份寫好的角色庫：兩個 preset 名冊裡的角色（照這個專案的 repo 寫出負責的文件），加上前端工程師（`docs/frontend/`）、後端工程師（`docs/backend/`）、UI 設計（`docs/ui/`）與資安（`docs/security/`）。角色庫在 `internal/council/roles/library.yaml`；兩個 preset 一開始都不放前端與後端，因為 generic 不知道專案是不是網站，godot-go 的技術文件由技術負責人一個人寫。

```yaml
language: ""           # 議會用什麼語言寫；空的時候跟需求的語言走
model: sonnet          # 沒有自己指定模型的角色用這個
effort: high           # 沒有自己指定的角色想得多深；不寫就用 claude CLI 的預設
provider: ""           # 誰來回答主持人與沒有自己選的角色：空的（或 claude）是這台電腦的 Claude CLI；agy 是這台電腦的 agy；codex 是這台電腦的 Codex CLI；或 providers 裡的一個名字
limits:
  topics: 8            # 議程最多幾個議題
  disputes: 2          # 一個議題最多辯幾個爭點；其餘直接交給決策角色
  dispute_rounds: 2    # 每個爭點來回幾次
  calls: 200           # 一次規劃最多幾次模型呼叫
  parallel: 3          # 同時幾個呼叫
  timeout_seconds: 600 # 一次發言（提案、發言、對辯、裁定）最多等多久
  writing_timeout_seconds: 1800 # 一次寫文件、對照規則、排工作清單、照你的意見重讀文件最多等多久；不會比上一項短
roles:
  - id: producer
    title: Producer
    decides: true      # 由這個角色裁定談不攏的爭點（恰好一個）
    stance: |
      你為「做得完、值得做」負責：範圍、時程、砍什麼。
      反對不在核心循環裡的功能，也反對「順便做一下」。
    owns:
      - docs/product/
  - id: tech-lead
    title: Tech Lead
    plans: true        # 由這個角色擬票券清單（恰好一個）
    stance: |
      你為「做得出來、維護得動」負責。反對沒有驗收條件的需求，
      也反對還沒量過就說做不到。
    owns:
      - backend/docs/
      - frontend/docs/
  - id: security
    title: Security
    provider: codex    # 這個角色改問 Codex；沒寫 model，用 Codex 自己的預設
    effort: high
    stance: |
      你為「不被攻破、不洩漏」負責。
    owns:
      - docs/security/
```

`provider` 寫 `agy` 時，主持人與每個角色都改問這台電腦的 agy（見 [agy](#agy)）：模型照 agy 的名稱，沒寫就用 agy 自己的預設，想多深和 Claude CLI 一樣是 `low`…`max`。`provider` 寫 `codex` 時，改問這台電腦的 Codex CLI，用你 `codex login` 的登入：模型照 Codex 的名稱，沒寫就用 Codex 自己的預設；想多深照那個模型收的（見上面 `implementer.effort` 的 Codex）。每一題都在一個空的暫存資料夾裡、唯讀沙盒、不讀你的 Codex 設定（只讀登入放在哪裡），不留對話。Codex 不回報金額，`awkit calls` 記成金額不明。`provider` 寫 [`providers`](#providers) 裡的一個名字時，主持人與每個角色都改問那一家的 API，`model` 與 `effort` 就是那一家的名稱（例如 `gpt-5-mini`、`minimal`）：名冊沒寫 `model` 時用那個 provider 的 `model`（不是 `sonnet`），兩邊都沒寫，開會前就會停下來說；`effort` 照原樣送出，收不收由那一家決定。設定頁換 provider 時，會清掉名冊，以及跟著整場的角色的模型和想多深。

每個角色也可以寫自己的 `provider`，和名冊的 `provider` 同一套名字，例如資安用 `codex`、商業分析用 `agy`、架構用 `claude`；沒寫就跟名冊的一樣。不同家的模型盲點不同，各自扮演適合的角色，議會挑得出的問題比較多。
- 角色跟名冊同一家時，沒寫的 `model`、`effort` 用名冊的。
- 角色在別家時，名冊的 `model`、`effort` 是另一家的名稱，不能沿用：
  - 沒寫 `model`：Claude CLI 用 `sonnet`，agy 與 Codex 用它們自己的預設，其他廠商用它在 [`providers`](#providers) 裡的 `model`；
  - 沒寫 `effort`：用那一家自己的預設。
- 想多深照那個角色的那一家檢查。
- 主持人照舊用名冊的 `provider`、`model`、`effort`。
- 開會前會確認每一家都能用：CLI 在 PATH 上，其他廠商的金鑰環境變數有值。有一家不能用，會議不會開始，並說是哪一家、哪幾個角色用它。登入有沒有效、額度夠不夠，只有真的問才知道。

| 角色的鍵 | 說明 |
|---|---|
| `id` | 必填。小寫字母、數字與連字號。出現在會議紀錄與其他角色的發言裡。`moderator` 與 `reader` 不能用：主持人與不選邊的讀者每場會都在，紀錄用這兩個名字記它們 |
| `title` | 介紹這個角色時用的稱呼；沒寫就用 `id` |
| `provider` | 誰來回答這個角色：`claude`、`agy`、`codex` 或 `providers` 裡的一個名字；沒寫就用名冊的 `provider`。見上面 |
| `stance` | 必填。這個角色主張什麼、反對什麼。立場要寫得會互相衝突：一桌人都點頭的規劃沒有被檢驗過 |
| `owns` | 這個角色擁有的文件，路徑從專案根目錄寫起：一個資料夾（結尾加 `/`，例如 `docs/design/`、`backend/docs/`），角色在裡面寫、也可以開新檔；或一份檔案（`docs/qa/risks.md`）。文件是 Markdown 檔，或遊戲資料的表（`.csv`）與它的 schema（`.xml`），見[遊戲資料](#遊戲資料數值與文案)。一份文件只能有一個擁有者，而且只有擁有者會寫它：兩個角色不能列同一個路徑。一個角色的資料夾裡可以有別的角色列出的資料夾或檔案，那一部分就是別人的（例如 `gamedata/Datas/` 是數值企劃的，裡面的 `gamedata/Datas/text/` 是文案的）；同一個角色不能把自己資料夾裡的東西再列一次。不能是議會自己維護的檔案（`docs/decisions.md`、`docs/README.md`、`docs/plans/`，所以 `docs/` 整個不能當資料夾）、給 agent 的指示（`CLAUDE.md`、`AGENTS.md`），或以 `.` 開頭的目錄（`.claude/`、`.ai/`、`.github/`） |
| `model` | 扮演這個角色的模型，照它那一家的名稱；沒寫時，跟名冊同一家就用名冊的 `model`，別家就用那一家的預設 |
| `effort` | 這個角色想得多深。Claude CLI 與 agy 是 `low`、`medium`、`high`、`xhigh` 或 `max`，Codex 照那個模型收的，其他廠商照原樣送。沒寫時，跟名冊同一家就用名冊的 `effort`，別家就用那一家的預設。越高越仔細，也越慢、越花錢：負責裁定、反覆推敲的角色比較值得調高。那一家不收的值會讓名冊無法使用 |
| `decides`、`plans` | 各恰好一個角色為 `true`，可以是同一個角色 |

至少要有兩個角色。

### 會議怎麼開

1. **議程**：主持人（用名冊的 `model` 與 `effort`，不選邊）讀需求、名冊與現有的文件，排出議程，存在 `docs/plans/<plan>/agenda.yaml`。每個議題寫明：要回答什麼（`question`）、誰主講（`lead`）、誰依序發言（`speakers`）、先讀哪些文件（`reads`）、結束時寫進哪些文件（`writes`）。寫文件的角色一定在發言名單裡。`reads` 也可以是專案裡已經在的文字檔，例如設定或契約（`gamedata/luban.conf`、`api/match.proto`）；以 `.` 開頭的目錄裡的檔案不行。
2. **只有你答得出來的問題**：議程也列出這些問題。用 `awkit plan --ask` 時，第一個議題開始前會問你；沒問的話，決策角色在用到時寫下假設。
3. **逐議題**：主講者先讀文件、提出方案；其他角色照順序發言，每個人都看得到前面的人說了什麼，看到不能接受的就提出異議；兩個角色有分歧時直接對辯（`dispute_rounds` 回合）；主持人整理；決策角色裁定，寫進 `docs/decisions.md`；擁有者把結論寫進 `writes` 裡自己的文件（照下一節的規則）。下一個議題從這些文件開始。決策只記「文件要照著做、而且當初可以有別的選擇」的事，一個議題最多 8 條決策、4 條假設；大家同意的細節由擁有者寫進文件。票券長什麼樣、要哪些欄位，不是會議決定的事。
4. **工作清單**：規劃角色把整個計畫排成里程碑（每個都是看得到在運作的東西），只為第一個里程碑擬票；其他角色可以反對一次。其餘里程碑等第一個做完再規劃。

議程是你的：想改議題、順序或發言的人，停下來改 `agenda.yaml`，再用 `awkit plan --resume <plan>` 接續。已經開過的議題維持原樣；要重開一個議題，給它新的 `id`。

接續的會坐的是它開始時的角色：每場會第一次開時，把名冊存一份在 `.ai/state/council/<plan>/roster.yaml`。`--resume` 時，桌邊有誰、每個角色的稱呼、立場、負責的文件、誰裁定、誰排工單，照那一份；其他照專案現在的名冊：誰來回答、每個角色的那一家、模型與想多深（三個是一組，一起照現在的）、語言、上限。所以設定頁調高的時限、換的 provider 會用在接續的會，新加的角色只出現在新開的會。現在的名冊裡已經沒有的角色，照它原本的那一家、模型與想多深；它原本跟著名冊、名冊又換了一家時，改用新那一家的預設（原本的是另一家的名稱）。要整份換掉，用 `--roster <檔案>`；角色變了，已經記下的回答對不上，那幾步會重問。議程需要的呼叫次數超過 `limits.calls` 時，第一個議題開始前就會停下來告訴你。

會議紀錄：`docs/plans/<plan>/minutes.md` 是總表（議程、問答、決策、文件、里程碑、票），每個議題另有一份 `docs/plans/<plan>/topics/<編號>-<id>.md`（誰說了什麼、對辯、主持人的整理、裁定、寫了哪些文件）。

### 文件照專案的規則寫

議會寫文件時遵守 `.claude/rules/` 裡的規則，不是 awkit 內建的格式：

1. 每個角色拿到「對它要寫的檔案生效」的規則全文：`paths` 符合那些檔案的規則，加上沒有 `paths` 的規則。判斷方式與 Claude Code 載入規則的方式相同。AWK 自己出貨的規則（`.claude/rules/_kit/`）講的是 git 的做法，不在其內。
2. 寫完之後，由一個不選邊的讀者（用名冊的 `model` 與 `effort`）拿同一批規則逐份對照，列出文件與規則不一致的地方。
3. 有不一致時，擁有者修一次。要搬到別人文件裡的內容，擁有者從自己的文件拿掉並指向那份文件。
4. 讀者再回答一件事：剛才列的那幾點，哪些還在。它不重新整份檢查（每次重看都會找到別的，收不了斂）。
5. 還在的幾點不再來回：記在會議紀錄的 `By the project's rules` 一節，`awkit plan` 結束時也會列出來，由你決定改文件還是改規則。

文件放哪裡、檔頭寫什麼、可以宣稱什麼狀態、超過多長要拆，都由規則決定（起始的那一份是 `docs-source-of-truth.md`）。專案沒有對這些檔案生效的規則時，文件只以標題與一行擁有者、日期開頭，也不做對照。

規則全文合計超過 60000 位元組時，先放有指名這些檔案的規則，再放通用的；放不下的規則只列出檔名，會議紀錄會寫明哪些沒有傳給角色。只對照這次會議寫出的文件；擁有者維持原樣的文件不在其內。

每個角色在每一次發言前都看得到名冊裡全部的文件、位置與擁有者。有哪些文件、放在哪裡、由誰寫，不是會議可以決定的事：要改就改名冊。

### 遊戲資料：數值與文案

遊戲讀的數值與玩家看到的字，不寫在文件裡，寫在遊戲資料：Luban 讀的表。awkit 從專案根目錄下哪個資料夾有 `luban.conf` 知道它在哪裡；`awkit init --preset godot-go --scaffold` 會寫出 `gamedata/`：

```
gamedata/
  luban.conf         groups：c（客戶端）、s（伺服器）
  Defines/*.xml      schema：每張表的欄位、型別、group、白話說明
  Datas/*.csv        資料：一張表一個檔
  Datas/text/*.csv   文字表：key、zh_TW、zh_CN、en、_en_依據、_上限
```

規矩在起始規則 `gamedata.md`：數字不准空白（Luban 會讀成 0）、group 一律標、機率與權重只給伺服器、玩家看得到的字只放文字鍵、繁中是原文、英文過期要重看。

名冊裡，數值企劃擁有 `gamedata/Defines/` 與 `gamedata/Datas/`，文案擁有 `gamedata/Datas/text/`。一個議題要寫表與文字時：

1. 寫表的角色先寫；寫文字的角色後寫，並被告知剛寫好的表用到哪些文字表還沒有的鍵。
2. 都寫完之後，awkit 檢查遊戲資料（和 `awkit gamedata check` 同一套）。找到的問題交回該檔的擁有者修一次；文字表缺的鍵交給文案。
3. 修過還找得到的，記在議題紀錄的 `The check of the game data` 一節，`awkit plan` 結束時也會列出來。

給人審的兩頁放在計畫的資料夾：`docs/plans/<plan>/copy.md`（這次寫的文字，各語言並排、每個鍵用在哪張表哪一列、要注意的地方）與 `tables.md`（這次寫的表，每一欄的說明、文字鍵旁附原文）。它們從檔案產生，不手改；要改就改表。

隨時都可以檢查與審閱：

```bash
awkit gamedata check            # 沒過時結束碼是 1
awkit gamedata review copy      # 整份文字表，給人審
awkit gamedata review tables --out review/tables.md
```

Luban 本身（版本、生成伺服器端與客戶端的程式碼、接進 CI）由第一個里程碑的票做；在那之前，沒有程式讀得到這些資料。
