# 議會的角色各自選誰回答 — 設計

## 現在怎麼做（2026-12-14 讀過程式之後）

- 名冊（`internal/council/roster.go`）有一個 `provider`，給整場會議用。角色（`Role`）只有 `model` 與 `effort`。
- 名冊讀進來時（`applyDefaults`），沒寫模型的角色一律補上名冊的模型。整場在 Claude CLI 上時，名冊沒寫模型就補 `sonnet`。
- 每一步都經 `X.Voice()` 拿到 `Voice{Model, Effort}`，再由 `session.settle` 交給 `Model.Ask(voice, prompt)`。主持人與不選邊的讀者用名冊的 `Voice()`，角色用自己的。
- `awkit plan` 的 `councilModel` 只建一個 provider（`provider.Named(cfg, roster.Provider)`），整場都問它。
  - 用其他廠商時，先 `CheckProvider`：那一家在設定裡，每個聲音都有模型可問（自己的，或那一家的預設）。
  - 再 `UseModel`：沒寫模型的補上那一家的。
- 接續的會（`PlanRoster`）：桌邊的角色照會議開始時存的那份，誰來回答、模型、想多深照專案現在的名冊。現在的名冊沒有的角色保留原本的模型；整場換了一家時清掉，因為原本的是另一家的名稱。
- 設定頁：
  - 「整場會議」有「誰來回答」，換一家時，名冊與每個角色的模型、想多深都清掉。
  - 每個角色的模型與想多深的選項，跟著整場的那一家。
  - 存檔前 `rosterOnProvider` 用 `CheckProvider` 檢查；整場在 Claude CLI 上就跳過。
- `awkit doctor`：用到 agy 的人裡有沒有「the council」、每一家 API 被誰用，都只看名冊的 `provider`。
- 每次呼叫的紀錄本來就記了回答的是哪一家（`calls.Ask` 記 `p.Name()`）。

## 做法

### 名冊

角色多一個鍵 `provider`，和名冊的 `provider` 同一套名字：
- `claude`：Claude CLI；
- `agy`：這台電腦的 agy；
- `codex`：這台電腦的 Codex CLI；
- `providers` 裡的一個名字：那一家的 API；
- 沒寫：跟整場會議一樣。

```yaml
provider: claude          # 整場：主持人，以及沒寫 provider 的角色
model: opus
roles:
  - id: architect         # 跟整場：Claude CLI 的 opus
  - id: security
    provider: codex       # Codex；沒寫 model，用 Codex 自己的預設
    effort: high
  - id: business
    provider: agy         # agy（Gemini）
    model: gemini-3-pro
```

主持人照舊用名冊的 `provider`、`model`、`effort`。主持人不選邊，不必和任何角色同一家。

### 角色的聲音怎麼補（`applyDefaults`）

每個角色先定下自己的那一家：寫了就是它，沒寫就是名冊的。名字統一成 `cliName`：沒寫等於 `claude`。

- **跟整場同一家**（沒寫，或寫的和名冊的是同一家）：沒寫模型就用名冊的模型，沒寫想多深就用名冊的想多深。和現在一樣。
- **別家**：名冊的模型、想多深是另一家的名稱，不能沿用。
  - Claude CLI：沒寫模型就用 `sonnet`（`DefaultModel`），想多深沒寫就是 CLI 自己的預設。
  - agy、Codex：沒寫就交給它自己決定。
  - 其他廠商：沒寫模型就用那一家設定的 `model`（`UseModels`，見下），兩邊都沒有就開會前停下來。

補完之後，每個角色的 `Provider` 都是它實際的那一家。`Role.Voice()` 與名冊的 `Voice()` 都帶上 `Provider`。

### 檢查（`Validate`、`CheckProvider`）

- 每個角色的 `provider` 名字要合法：`claude`、`agy`、`codex`，或合法的 provider 名字（`config.ProviderNamed`）。
- 想多深照**那個角色的那一家**檢查：Codex 照 `codexcli.ValidEffort`；Claude CLI 與 agy 照 `claudecli.ValidEffort`；其他廠商照原樣送，收不收由那一家說。
- `CheckProvider(providers)` 檢查每個聲音（主持人加每個角色）：
  - 用到的每一家 API 都在設定的 `providers` 裡。
  - 在那一家上沒寫模型的聲音，那一家要有預設模型。

  照「主持人、角色的順序」檢查，第一個錯就停。錯誤訊息說是哪一家、哪幾個聲音，以及要在名冊寫它們的模型，或寫那一家的 `model`。
- `UseModels(providers)`：每個在 API 上、沒寫模型的聲音，補上它那一家的 `model`。會議的紀錄寫的是實際問的模型。

### 問誰（`council.Asking`）

- `Voice` 多 `Provider`（名字統一過）。
- `Asking` 改成帶一組 provider，以名字對應（`Providers map[string]provider.Provider`）。每次照聲音的 `Provider` 選，找不到就回錯誤，不會悄悄改問別家。
- `ClaudeCLI` 拿掉：它不管聲音是哪一家都問 Claude，角色能選別家以後就是錯的。
  - `council.Run` 沒給 `Model` 時，改成 `Asking{Providers: {claude: provider.Claude{}}}`。名冊有角色在別家時，那個角色的問題會得到「沒有 X」的錯誤，不會被 Claude 冒名回答。
  - `awkit plan` 的 `planModel` 改成 `nil` 代表「照名冊建」，測試照舊換成自己的。
- `councilModel` 收集名冊用到的每一家（主持人的、每個角色的，`Roster.Providers()`）：
  1. 有其他廠商就讀設定，`CheckProvider`、`UseModels`；
  2. 每一家建一次（`provider.Named`）；
  3. 開會前逐一確認每一家能用（`provider.Ready`，見下）。
- 每次呼叫的紀錄照舊記回答的那一家；會議自己的問答檔，標題的聲音多寫是哪一家（`Voice.String`：Claude CLI 的照舊是「opus, effort max」，別家的是「gpt-5.5 on codex, effort high」，沒寫模型是「codex's own model」）。

### 開會前確認每一家能用（`provider.Ready`）

一場會可能用到三家。現在是問到那一家才知道 CLI 不在，輪到某個角色時，會議已經花了前面的時間和錢。

- 新的可選介面：provider 有 `Ready() error` 就用它，沒有就算能用。
  - Claude CLI、Codex、agy：程式在 PATH 上（和 `Ask` 開頭的檢查同一個）。
  - OpenAI 相容的 API：金鑰的環境變數有值（不讀出、不印）。
- `councilModel` 對每一家都確認，第一個不能用的就停下來，說是哪一家、哪幾個聲音用它。
- 登入有沒有效、額度夠不夠，只有真的問才知道，這一步不問。問了才發現的，照舊是那一步的錯誤。

### 接續的會（`PlanRoster`）

和現在同一個原則：桌邊的角色照開始時的那份，聲音照專案現在的名冊。
- 現在的名冊有這個角色：`provider`、`model`、`effort` 三個一起照現在的（三個是一組的，不能只換其中一個）。
- 現在的名冊沒有這個角色：
  - 它自己寫了 `provider`，三個都照原本的；
  - 它沒寫，跟著整場，而整場換了一家，就清掉模型與想多深，改用新那一家的預設。

### 設定頁

- 後端 `settings.Role` 多 `Provider`：
  - 讀（`ReadRoster`）與寫（`setRole`，鍵的順序放在 `title` 之後）；
  - 三方合併時，角色照舊整組比對（`sameRoles` 也比 `provider`）。
- 存檔前的 `rosterOnProvider` 不再因為整場在 Claude CLI 上就跳過：任何一個角色用到其他廠商都要檢查。
- 頁面：
  - 「整場會議」的「誰來回答」說明改成「沒有另外選的角色都用它」。換一家時，清掉名冊的模型與想多深，以及**跟著整場的**角色的模型與想多深；自己選了一家的角色不動。
  - 每個角色多一個「誰來回答」，第一個選項是「跟整場一樣（目前是 X）」，其他和整場的選項相同。換一家時清掉這個角色的模型與想多深。
  - 每個角色的模型與想多深照**它自己的那一家**：
    - 選項：Claude 的模型清單、agy 或 Codex 這台電腦列出的清單、其他廠商的文字欄；
    - 「沒寫時用什麼」的字：跟整場同一家就是「跟整場一樣（…）」，別家就是那一家的預設，例如「預設（Codex 自己決定）」「預設（sonnet）」「預設（gpt-small）」。
  - 頁面自己的檢查（`rosterProblems`）也逐個角色看：角色選的那一家不在設定裡，或那一家沒有預設模型、這個角色也沒寫，就標在那個角色上。
  - 三個欄位（誰來回答、模型、想多深）抽成一個元件，整場與每個角色共用。
- 會議頁讀的角色（`RoleView`）多 `provider`，角色卡上寫是哪一家回答。

### `awkit doctor` 與其他

- 用 agy 的有沒有「the council」、每一家 API 被誰用：主持人與每個角色都算。
- `awkit plan` 開始時那一行（幾個角色、誰裁定），多說每一家各有誰，例如「claude: architect, product-owner; codex: security」。

## 不做的

- 主持人另外選一家：主持人就是名冊的 `provider`。
- 依角色另設上限（時間、次數、同時幾個）：上限照舊是整場的。
- 在設定頁或開會前檢查登入與額度：只有真的問才知道。擁有者的 Codex 目前沒有額度，選 Codex 的角色在加值之前，輪到它的那一步會失敗，錯誤裡有 Codex 自己說的原因。

## 驗證

- `council`：
  - 名冊讀寫：角色的 `provider`；
  - 補聲音：同一家沿用整場，別家用那一家的預設；
  - 想多深照角色的那一家檢查；
  - `CheckProvider`、`UseModels` 逐個聲音；`Providers()`；
  - `Asking` 照聲音選 provider，沒有的那一家回錯誤；
  - `Voice.String`；
  - 接續的會：三個一組照現在的；角色不在時，自己選了一家的保留，跟整場的在整場換家時清掉；
  - 一場用替身模型的會，每一步問的是那個角色的那一家。
- `awkit plan` 的 `councilModel`：每一家建一次；別家的角色補那一家的模型；有一家不能用（PATH 上沒有、金鑰沒設）就停下來並說是誰。
- `provider.Ready`：四種。
- `settings`：讀寫與保留註解、三方合併、存檔前的檢查。
- `kickoff`：agy 與其他廠商的使用者算進角色。
- 工作台：`RoleView.provider`；設定頁的頁面測試（vitest）：換整場時只清跟著整場的角色、換角色只清那個角色、預設的字、檢查。
- 真的 `awkit ui`，1366 與 390：在設定頁把一個角色設成 Codex、一個設成 agy，模型清單跟著換，存檔，名冊檔照寫；換整場的那一家時，自己選了一家的角色不動。
- 真的開一場混合的會（Claude CLI 與 agy 各至少一個角色，在專案外的測試專案）：要先問擁有者，他同意才跑。
