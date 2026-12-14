# 工作台 — 設計

## 4c 名冊的角色範本（先於 4b 做）

### 要解決的事

設定頁「議會名單」的「加一個角色」只給一張空白表單：名稱、代號、立場、負責的文件都要自己寫。擁有者在 2026-12-08 看到時問：企劃、前端、後端那些角色呢？為什麼沒有預設的可以選？

現況：

- 新專案的名冊照 preset 來（`internal/council/rosters/*.yaml.tmpl`）：
  - generic 四個角色：Product Owner、User Advocate、Architect、Skeptic。
  - godot-go 六個角色：Producer、Game Designer、Numerical Designer、Writer、Tech Lead、QA。
- 從 #253 議會第一版起，兩個 preset 都沒有分前端與後端：技術文件由 Architect 或 Tech Lead 一個人負責，每個 repo 一份。
- 名冊的規則（`Roster.Validate`）：
  - 同一個路徑只能有一個角色負責。一個角色的資料夾裡，可以有另一個角色負責的檔。
  - 正好一個角色裁定（`decides`），正好一個角色排工單（`plans`）。

### 做法

**角色庫**（`council.RoleTemplates(repos)`）：可以加進名冊的角色，每個都已經寫好立場與負責的文件。

- 來源：
  - 兩個 preset 名冊裡的角色：用這個專案的 repo 寫出來，所以負責的 repo 文件是這個專案的。
  - 新的 `rosters/library.yaml.tmpl` 裡的角色：
    - 前端工程師（`frontend`）、後端工程師（`backend`）。
    - UI 設計（`ui-designer`）：畫面、互動、元件。
    - 資安（`security`）。
- 立場照現有 preset 的寫法，用英文寫給模型讀。名稱（`title`）也照 preset，用英文。
- 每個角色另外有給人看的中文名稱與一句說明（例如「後端工程師：伺服器、API、資料怎麼存」），只在挑選時顯示。
- 負責的文件：
  - 前端 `docs/frontend/`、後端 `docs/backend/`、UI 設計 `docs/ui/`、資安 `docs/security/`。
  - 都不和 preset 的路徑撞，也不和 repo 的工程文件（`<repo>/docs/`）撞。那份還是 Architect 或 Tech Lead 的。
- 角色庫裡的角色都不裁定、也不排工單。名冊裡已經有人負責這兩件事，換人在表單上勾。
- 同一個代號只出現一次：兩個 preset 都有的，用先出現的那個。

**伺服器**：設定頁讀的 `SettingsView` 多一個 `role_templates`，用設定檔裡的 repo 算出來。

**頁面**：「加一個角色」打開一個清單，分三組：

- 通用：產品負責人、使用者代言人、架構師、找漏洞的人、資安。
- 遊戲：製作人、遊戲企劃、數值企劃、文案、技術負責人、QA。
- 工程與設計：前端工程師、後端工程師、UI 設計。

每個寫中文名稱、一句說明、會負責的文件。最下面是「空白角色」，就是現在的那張空白表單。

選了之後，名稱、代號、立場、負責的文件帶進一張新的角色表單，和其他角色一樣可以改：

- 名冊裡已經有同一個代號的角色，那一項不能選，寫「已在名單裡」。
- 會負責的文件裡，已經有別的角色負責的那幾項不帶進來，表單上說哪幾項因為這樣沒帶。

新專案（4b）的表單之後也從同一份角色庫挑。

### 不做的

- 不改兩個 preset 的預設名冊：generic 不知道專案是不是網站，預設不放前端與後端。
- 不讓人另存自己的範本：名冊本身就在 repo 裡。

### 驗證

- Go：
  - 角色庫的每個角色都寫得出來、代號不重複、立場不是空的、負責的路徑合規則（`checkOwnedEntry`）。
  - 每個角色加進兩個 preset 的名冊（扣掉已經有人負責的路徑）之後，名冊都還通過 `Validate`。
  - 伺服器回 `role_templates`。
- 網頁：從範本加一個角色的規則（代號、扣掉的路徑、不裁定不排工單）。
- 真的 `awkit ui`，兩種寬度：從清單加後端工程師、加一個已經在名單裡的、加空白角色；存檔前的檢查不報錯。

### 實作（4c，2026-12-08）

照設計做。

- **角色庫**：`internal/council/templates.go` 的 `RoleTemplates(repos)`。preset 從內嵌的 `rosters/` 讀，generic 排第一；一個 preset 的名冊寫不出來（例如 repo 在專案外面），就連它的角色一起略過。新角色在 `internal/council/roles/library.yaml`。
- **伺服器**：設定頁的 `SettingsView.role_templates`，由 `internal/settings` 的 `RoleTemplates(files)` 用設定檔的 repo 算出來；專案還沒有名冊時也有。
- **頁面**：
  - 中文名稱、說明、分組放在頁面那一側（`web/src/pages/settings/roles.ts`），伺服器只給代號、英文名稱、立場、負責的文件與來源。頁面沒有中文說法的角色，用它的英文名稱、放在「通用」。
  - 「加一個角色」的對話框在 `RosterForm.tsx`（`AddRole`）。伺服器沒給角色庫時，按下去直接加空白角色，和以前一樣。
  - 新角色記著哪幾項沒帶進來（`DraftRole.dropped`），只在表單上顯示，送出前拿掉；改了負責的文件，這段說明就收起來。

驗證：

- Go：`internal/council` 的四個測試：
  - 14 個角色、順序、每個都合規、架構師負責的是這個專案的 repo 文件。
  - 每個角色加進三種專案的預設名冊（扣掉已經有人負責的路徑）後，名冊都還通過 `Validate`。
  - preset 寫不出來時只剩角色庫的四個。
  - 角色庫本身不裁定、不排工單。
- 工作台的設定測試也檢查回傳的角色庫。
- 網頁：vitest 5 個。
- 真的 `awkit ui`（`p4c/wb/check.sh`），1366 與 390 兩種寬度，專案有名冊（其中一個自己的角色負責 `docs/backend/`）與沒有名冊兩種情況，共 98 項全過：
  - 分組與 14 個角色、已在名單裡的不能選。
  - 對話框不超出畫面、窄螢幕捲得到最後一張、Esc 關掉不加。
  - 選後端工程師帶進名稱、代號、立場與焦點，不裁定、不排工單，被佔的 `docs/backend/` 沒帶進來並說明。
  - 選過的不能再選；選遊戲企劃；空白角色照舊要求立場。
  - 整張表沒有錯。
  - 沒有 console 錯誤。

## 4b 新專案

### 要解決的事

工作台現在只收已經用 `awkit init` 設定過的資料夾（`ResolveProject` 要有 `.ai/config.yaml`，專案頁也這樣寫）。一般使用者要開新專案，還是得開終端機，做這幾件事：

1. `awkit init` 回答問題。
2. `git init`，第一個 commit。
3. 在 GitHub 建 repo，接上 `origin`。
4. 推上 main 和 develop。開工前的檢查要 `origin` 上有整合分支（`CheckIntegrationBranch`）。

`awkit init` 自己不碰 git：不 init、不 commit、不推，最後的摘要只叫人自己做。程式裡也沒有任何地方建 GitHub repo，或第一次推上分支。

### 做法

分兩段，因為兩段的性質不同：

- **在這台電腦上設定好**：只動那個資料夾，幾秒鐘做完。由伺服器在請求裡直接做，做完就把專案加進清單。
- **連上 GitHub**：要連網路，而且會在 GitHub 上留下東西。照工作台既有的做法另起一個程序（`awkit detach`），把進度寫進紀錄，頁面跟著看。關掉工作台，它也會做完。

兩段都可以單獨重做：做到一半失敗，再按一次，會從沒做完的地方接著做，已經做好的不重做。

#### 第一段：在這台電腦上設定好

`POST /api/new`。輸入是資料夾的完整路徑，加上表單的答案。

1. **資料夾**
   - 不存在：它的上一層要存在，只建這一層。
   - 已經有 `.ai/config.yaml`：不重寫設定，直接往下做 git 那一步。這樣「`awkit init` 做過、git 還沒弄」的資料夾也能用。
   - 舊的檔案位置（`.ai/config/workflow.yaml`）：不做，說要先 `awkit upgrade`。
   - 有檔案、但不是 git repo：不做，說要先在終端機 `git init`，把要的檔案 commit 好再來。裡面的檔案該不該進版控、有沒有密鑰，awkit 判斷不了。
2. **寫入 AWK 的檔案**：`install.Install`，和 `awkit init` 同一個函式。答案對應到 `install.Options`：preset、骨架、執行者、分支、已經決定的事（`Answers.Decided`）、contract 放哪（多個 repo 的 preset 才有）。
3. **git**（新函式 `install.SetUpGit`，可以重做）：
   - 不是 git repo：`git init`，第一個分支就叫發版分支（預設 `main`）。
   - commit：只放 AWK 寫的檔案，用明確的路徑：設定、名冊、`.claude/` 裡 kit 的檔與起始規則、`CLAUDE.md`、`AGENTS.md`、`.gitignore`、`.gitattributes`、產生的 CI workflow、骨架的檔案。commit 訊息 `[chore] set up AWK`。
     - 已經 commit 過、沒有變的，就不再 commit。
     - 人自己其他還沒 commit 的改動不碰。
   - 只在發版或整合分支上 commit，或 repo 還沒有任何 commit 時。HEAD 在別的分支就不做，說要先切回去。
   - 整合分支不存在：從發版分支建出來。只有一條主線（兩者同名）時，不建。
   - git 的 `user.name`／`user.email` 沒設，commit 會失敗：照實說，附上設定的指令。
4. **加進工作台的專案清單**，回傳專案的 id。

#### 第二段：連上 GitHub

新指令 `awkit connect`，在終端機也能用。工作台以 `awkit detach` 執行它。

- `awkit connect --create <owner>/<name>`：用這台電腦的 gh 建一個**私人** repo，接成 `origin`，再推分支。
  - gh 要已登入，`owner/name` 不能已經存在。
  - 用 `gh repo create <owner>/<name> --private --source . --remote origin`：remote 用 https 還是 ssh，照 gh 自己的設定。
  - 只建私人的，沒有公開的選項。
- `awkit connect --remote <url>`：專案還沒有 `origin` 時，接上一個已經有的 repo，再推分支。
- `awkit connect`：已經有 `origin`，只推分支。
- **推分支**：發版分支與整合分支（從設定讀），`origin` 上沒有的才推（`git push -u origin <分支>`）。
  - `origin` 上已經有、內容和這裡不同：不動它，照實說。
  - 不 force push，不推別的分支。
- **重做**：`origin` 已經指向 `<owner>/<name>` 時，不再建 repo，直接往下做。所以建好了、推失敗，再按一次就只推。
- **紀錄**：`.ai/state/connect.json`，結構和 `awkit settings apply` 的一樣：程序、狀態、正在哪一步、原因、最後幾行輸出、時間。
  - 步驟：`check`、`create` 或 `remote`、`push <分支>`、`done`。
  - 串流多一個 `connect` 區塊，頁面會跟著更新。
  - 同一個專案同時只有一個在跑。

**先問他。** 在 GitHub 上建 repo，只在人明確確認之後做：

- 頁面上要勾「在 GitHub 建立 `<owner>/<name>`（私人）」才能送出。
- 伺服器端也檢查：請求裡的 `confirm` 要和 `create` 一字不差，不然拒絕。

接上已經有的 repo、推分支，也會在確認頁列出來，人按了才做。

### 頁面

專案頁多一個「新專案」按鈕。沒有任何專案時，它就是頁面上主要的那個按鈕。按了進到 `#/new`（不屬於任何專案），由上往下四段：

1. **資料夾**：輸入完整路徑，伺服器看了之後（`POST /api/new/inspect`）說它看到什麼、接下來會做什麼。
   - 看的項目：
     - 資料夾在不在、是不是空的。
     - git：是不是 repo、有沒有 commit、目前在哪個分支、有沒有沒 commit 的改動、`origin`。
     - 有沒有 AWK 的設定（新的或舊的位置）、本機與 `origin` 上的分支。
     - 有沒有專案自己的規則（`install.HasOwnRules`）。
     - 這台電腦上的 claude、codex、gh：gh 有沒有登入、登入的是誰。
   - 已經設定過 AWK、git 也好了的資料夾：直接「加入」。
2. **專案**：名稱（預設資料夾名）、preset（generic／godot-go，各一句說明）、要不要骨架（godot-go）、誰寫程式（codex／claude-code）、整合與發版分支、已經決定的事（每個 repo 一欄，可以空著）。
   - 預設值和 `awkit init` 一樣：執行者看這台電腦上有哪個 CLI。
   - 分支：已經有 repo 的，照 `install.DetectBranches`；新的是 develop 與 main。
3. **GitHub**，三選一：
   - 已經有 `origin`：只用它，這一段只顯示網址。
   - 「用我的 gh 帳號建一個私人 repo」：owner 預設是 gh 登入的帳號，名稱預設是資料夾名。gh 沒登入時不能選，並說要在終端機 `gh auth login`。
   - 「我已經有一個空的 repo」：輸入網址。
   - 「先不連」：專案照樣建好。開工前的檢查會說缺 remote；專案的總覽多一張「連上 GitHub」卡，同一份表單，之後再連。
4. **確認**：列出每一件會做的事，再按「建立專案」：
   - 會寫哪些檔。
   - git 要做什麼：init、commit 哪些檔、建哪個分支。
   - GitHub 上要建哪個 repo、要推哪幾條分支。

按下去之後同一頁顯示進度：第一段的結果，然後第二段的每一步。做完是「打開專案」，並說接下來要做什麼：

- 健康檢查：Docker、代理的映像、登入。
- 規劃。

失敗時說在哪一步、為什麼，按「再試一次」從那裡接著做。

健康檢查裡「Git Remote」或「Integration Branch」沒過的那一項，也連到「連上 GitHub」那張卡。

### 不做的

- 公開的 repo。
- 為一個還有別的檔案、但不是 git repo 的資料夾決定哪些檔要進版控。
- 改 `awkit init` 的行為：終端機照舊。它最後的摘要在沒有 `origin` 時多提一句 `awkit connect`。

### 驗證

- Go：
  - `SetUpGit` 的每種資料夾：空的、新的 repo、已經有 commit、有人自己的改動、在別的分支、還沒有 commit、重做。
  - 檢查資料夾的每種結果。
  - `awkit connect` 用替身 gh：建 repo 時在暫存資料夾建一個 bare repo 當 `origin`。要驗的有：
    - 推分支。
    - 已經存在的 repo。
    - 建好之後重做。
    - `origin` 上已經有、內容不同的分支。
    - 不確認就不建。
  - 伺服器的各個位址。
- 網頁：表單的規則、確認頁列的事、進度的說法。
- 真的 `awkit ui`，用替身 gh，兩種寬度：從空資料夾建到能打開；已經 init 的資料夾；不能做的三種資料夾；建好之後在 GitHub 那一步失敗、再試一次；先不連、之後從總覽連。
- 真的 GitHub：建一個私人 repo，要先問擁有者。

### 實作（4b，2026-12-08）

照設計做，以下是和設計不同、或設計沒寫到的地方。

- **紀錄的位置**：`.ai/state/connect/connect.json`，和它的 log 放在自己的資料夾，不是 `.ai/state/connect.json`。放在 `.ai/state/` 下一層會被當成 run 的狀態，串流的 `status` 區塊會跟著動。
- **`awkit connect` 也會建整合分支**：發版分支在、整合分支這裡和 `origin` 都沒有時，從發版分支建出來再推。這樣終端機用 `awkit init`、自己 commit 之後，直接 `awkit connect` 也能用，不必先 `git branch develop`。和 `SetUpGit` 是同一條規則。
- **讀 `origin` 讀設定值本身**（`git config --get remote.origin.url`），不是 `git remote get-url`：後者給的是 `url.<base>.insteadOf` 改寫過的位址，拿來比對 `owner/name` 會對不上。
- **`awkit init` 做過、還不是 git repo 的資料夾**：設計說「直接往下做 git 那一步」，但它也符合「有檔案、不是 git repo」那條。定成：裡面只有 AWK 的檔案（`install.AWKPaths`，任何 preset 的起始規則）和骨架的檔案（`install.Scaffold` 的 dry run 認得的）時照樣做，commit 也只放這些；有別的檔案就照「有檔案」那條擋下，並列出前幾個檔名。已經有 commit 的 repo，骨架路徑上的檔案算是人自己的，不放進 commit。
- **多一種擋下的原因 `config`**：設定檔在、但讀不懂。
- **看資料夾不連網路**：`origin` 上的分支用 git 上次 fetch 時記下的（`refs/remotes/origin/*`），不跑 `git ls-remote`。gh 登入的是誰另外問（`GET /api/github`），表單打開時問一次。
- **GitHub 那段是四選一**：多了「用資料夾已經接上的 repo」（資料夾已經有 `origin` 時只有它和「先不推」）。
- **啟動時先寫一筆紀錄**：伺服器啟動 `awkit connect` 後，用它的 pid 寫一筆「開始中」的紀錄（只在還沒有紀錄時建立；程序自己的紀錄整個換掉它）。程序在寫第一筆之前就不見了，頁面會說停了、可以再試，不會一直顯示「開始中」。
- **頁面只認這次開始之後的讀取**：開始之前送出、之後才回來的讀取，可能是上一次的紀錄，丟掉不用（`useConnection`）。這是頁面測試抓到的。
- **git 推不上去時**：判斷是登入的問題（`terminal prompts disabled`、`Authentication failed` 等），叫人跑一次 `gh auth setup-git`。`awkit connect` 自己設 `GIT_TERMINAL_PROMPT=0`：它在背景跑，沒有終端機可以問帳密。
- **人給的資料夾不進 git 的參數**：看資料夾與 `SetUpGit`（以及 `DetectBranches`）讓 git 在那個資料夾裡跑（`cmd.Dir`），不用 `git -C <資料夾>`；路徑在被任何地方拿去用之前先檢查（完整路徑、沒有 `..`），和加入專案一樣。新專案的 git 照剛寫好的設定檔裡的分支設定，不直接用表單送來的值；`SetUpGit` 自己也檢查分支名稱，git 會當成選項讀的名字（手改過的設定檔可能有）擋下。這兩處是 CodeQL 在這個 PR 上抓到的。
- **專案內的「連上 GitHub」**是 `#/p/<id>/connect`，不在側邊欄，從總覽的卡片與健康檢查的那兩項進去。總覽的卡片只在沒有 `origin` 時出現；`origin` 上少了分支，由健康檢查的「Integration Branch」帶過去。
- **順手修的 5.5 遺留**：`awkit init --dry-run` 與 `awkit upgrade --dry-run` 不再列出 kit 已經沒有的 `.claude/agents/`。`awkit init` 的摘要在沒有 `origin` 時多一步 `awkit connect`，commit 訊息改成和工作台一樣的 `[chore] set up AWK`。

驗證：

- Go：
  - `internal/install`：`SetUpGit` 的空資料夾、使用中的 repo（人自己 staged 與沒 staged 的改動都原封不動）、在別的分支、還沒有 commit、在別的 repo 裡、整合分支從 `origin` 的建、git 不認得人、專案的 `.gitignore` 忽略了 AWK 的某個檔（那個檔不放進去，其他照放）；`AWKPaths`；表單共用的檢查與預設。
  - `internal/connect`（替身 gh 在暫存資料夾建 bare repo，`insteadOf` 指過去）：建 repo 與推分支、重做不再建也不再推、推到一半失敗後重做只推剩下的、git 登入不了、GitHub 上已經有同名的、`origin` 上的分支和這裡不同、接上已有的 repo、`origin` 是別的 repo、建整合分支、十種不能開始的情況、名稱與網址的檢查。
  - `cmd/awkit`：`awkit connect` 的用法、接上與重做、沒有 `origin`、一次只跑一個；`awkit init` 摘要的新一步。
  - `internal/workbench`：每種資料夾看起來的樣子與九種擋下的原因；從無到有（設定、規則裡已決定的事、只 commit AWK 的檔）、加骨架、`awkit init` 做過的、表單的每種錯、擋下的資料夾不寫任何東西、git 不認得人；`/api/github`；`/connect` 不勾確認不建、名稱不一字不差不建、一次一個、開始中的紀錄、程序不見了；串流的 `connect` 區塊。
- 網頁：vitest，`lib/newproject` 的規則 19 個、新專案頁的流程 4 個（建好並連上、擋下、git 不認得人再試、連線失敗再試）。
- 真的 `awkit ui`（`p4b/wb/check.sh`，替身 gh、自己的 git 設定與工作台設定檔），1366 與 390 兩種寬度，82 項全過：
  - 專案頁的「新專案」；四種擋下的資料夾都說原因、沒有表單、什麼都沒寫。
  - 從不存在的資料夾到 GitHub：名稱預設、骨架預設勾、分支名稱的錯、repo 名稱的錯、沒勾不能送、改名稱要重勾、確認頁九步；做完 GitHub 上有 main 與 develop、只有一個 commit、工作目錄乾淨、骨架在 commit 裡、已決定的事在規則裡、gh 建的是私人的；打開專案、總覽沒有「連上 GitHub」卡。
  - GitHub 上已經有同名的（390）：專案照樣建好、說原因、到連上頁改名字再連，原來那個 repo 沒被動。
  - `awkit init` 做過的資料夾（1366）：不問設定、先不連、總覽出現卡片、健康檢查連到連上頁、接上一個還不存在的 repo 失敗、建好之後再試一次成功、卡片消失。
  - 已經在清單裡的資料夾給「打開它」。
  - git 不認得人：說出設定的指令、可以再試、AWK 的檔寫好了但沒有 commit、沒有加進清單。
  - 表單、進度、失敗、連上頁在 390 都不超出畫面；沒有 console 錯誤。
- 沒做：在真的 GitHub 上建 repo（要先問擁有者）。

## 修正：設定頁的角色到不了會議（2026-12-14）

### 擁有者遇到的

2026-12-14，擁有者在測試專案 beta-tennis 的設定頁設了十個角色，開新規劃時「誰會參加」還是原本的四個：「設定了很多角色，但實際上開議會的時候卻沒得選，這很奇怪吧？這是明顯的 bug 吧」。同一頁的「誰來回答」也沒有 Codex：「為什麼沒有 codex 可以選？也是 bug 吧」。他在這個專案開的會，後段的「照擁有者的意見重讀文件」一次呼叫超過 600 秒被砍掉，會停在失敗。

### 原因

- **資料夾停在 main。** 4b 的 `SetUpGit` 在發版分支 commit、建出整合分支，但資料夾留在 main。設定頁存檔照設計走 PR 合併進 develop，再把資料夾更新到 develop：資料夾不在 develop，就「沒有跟著更新」（`record.left`），頁面叫人自己 `git pull`。開會、開工、設定頁讀的都是資料夾裡的檔案，所以開會讀到的是 main 上的四個角色。
- **沒有 Codex。** 議會（與教訓的濃縮）能問的是 `provider` 套件：Claude CLI、agy、其他廠商的 API。Codex 只做成了引擎的執行者（`agent` 的 codex adapter），沒有做成 provider。
- **時限只有一個。** 名冊的 `limits.timeout_seconds` 管每一次呼叫，預設 600 秒。寫文件、照意見重讀全部文件的角色會想很久，600 秒不夠。

### 做法

- **新專案停在整合分支。** `SetUpGit` 做完後，資料夾在發版分支、而且整合分支包含發版分支的每個 commit 時，切到整合分支（`GitSetup.Switched`）。整合分支少了發版分支的 commit（例如它是從 GitHub 上原有的建的，AWK 的 commit 只在 main 上），切過去 AWK 的檔案會從資料夾裡不見，就不切；git 因為會蓋掉人的改動而拒絕時也不切。兩種都留在原地，`GitSetup.Stayed` 說原因，完成畫面列成警告。
- **已經停在別的分支的專案，頁面說、按一下帶過去。** `GET /api/projects/{id}/tree` 說資料夾在哪個分支、整合分支在不在（這裡或 `origin`）、少幾個 commit、多幾個 commit、哪些設定檔和整合分支上的不同；只讀 git 已經知道的，不 fetch。`POST …/tree/sync` 把資料夾帶到 `origin` 的整合分支：fetch、切換、只往前（`--ff-only`）。這些情況不做，說原因（頁面用代碼換成白話）：
  - 有工作在跑、有會在開、有規劃在核可、設定正在套用（`busy`）。
  - 所在的分支有整合分支沒有的 commit（`ahead`）：切過去這些檔案會從資料夾裡不見。
  - git 拒絕切換（`switch`）：會蓋掉還沒 commit 的改動。
  - 這裡的整合分支有 `origin` 沒有的 commit（`diverged`）；連不上 `origin`（`fetch`）；`origin` 沒有整合分支（`noorigin`）。
  - 頁面：設定頁（套用進度下面）與「開新的規劃」頁最上面，資料夾不在整合分支、或設定檔和整合分支上的不同時，出現提示與按鈕（「切到 develop 並更新」／「更新到最新的 develop」）。套用進度「沒有跟著更新」那一格改指向這個按鈕，不再叫人 `git pull`。
- **每場會記住它開始時的角色。** 會第一次開時，把名冊檔原樣存在 `.ai/state/council/<plan>/roster.yaml`（`council.KeptRoster`）。`awkit plan --resume`、工作台放行議程與改議程、`awkit plan approve` 用 `council.PlanRoster`：桌邊的角色照那一份（有誰、稱呼、立場、負責的文件、誰裁定、誰排工單），其他照專案現在的名冊（誰來回答、每個角色的模型與想多深、語言、上限）；`--roster` 指定的整份優先。不然名冊在兩次之間改了（例如資料夾切到 develop），接續的會發現記下的回答對不上新的角色，會整場重問；只固定角色，是因為設定頁調高的時限、換的 provider 正是接續一場停下的會要用的，整份固定會變成另一種「設定到不了會議」。現在的名冊裡已經沒有的角色照它原本的模型；provider 換了時改用名冊的，因為原本的是另一家的名稱（和設定頁換 provider 時一樣）。在保存名冊之前就開始的會：資料夾要換分支（`tree/sync`）、設定套用要更新資料夾之前，`council.KeepRosters` 先把當時的名冊存給每一場還能接續的會（核可完成的不算）。
- **Codex 是議會與濃縮能問的 CLI。** 新的 `provider.Codex`：一次 `codex exec`，不問人（`-a never`）、不留對話（`--ephemeral`）、不讀人的 Codex 設定（`--ignore-user-config`，只讀登入放在哪裡 `cli_auth_credentials_store`）、不讀人的指令規則、唯讀沙盒、在一個空的暫存資料夾裡；答案是最後一則訊息（`-o`），用量從事件讀，不回報金額（紀錄裡是「金額不明」）。和引擎的 codex adapter 共用的部分（設定檔、`codex --help`、想多深的選項、事件）搬進新套件 `internal/codexcli`。`codex` 和 `agy` 一樣是名冊與 `lessons.distiller.provider` 能寫的 CLI（`config.OnCLI`），想多深是 Codex 的 `minimal`…`xhigh`；設定頁的「誰來回答」與「濃縮教訓」多一個 Codex，模型照 Codex 的名稱打字。
- **寫文件的步驟有自己的時限。** 名冊多一個 `limits.writing_timeout_seconds`（預設 1800，不會比 `timeout_seconds` 短），用在步驟名稱裡有 `documents`、`data`、`rules`、`list`、`review`、`sources` 的呼叫：寫文件與改寫、遊戲資料、對照規則、工作清單與它的審查、照擁有者的意見重讀、讀出處。議題的代號不算步驟的字（叫 `data` 的議題，發言不會變長）；角色的代號算，寧可等久一點，也不讓擁有者的重讀拿到短的時限。設定頁多一格「一次寫文件最多等多久」。

### 不做的

- 不自動切換使用者的分支：只有新專案在設定的當下切；已經存在的專案由人按按鈕。
- 開會前選這場要哪幾個角色（擁有者還沒回答要不要）。
- 讓 `awkit settings apply` 在資料夾不在整合分支時自己切過去：人可能正在別的分支上做事，切不切由人決定。

### 驗證

- Go：
  - `internal/install`：空資料夾與使用中的 repo 做完停在 develop；整合分支從 `origin` 的建、少了 main 的 commit 時留在 main，AWK 的檔都還在；git 拒絕切換時留在 main，人的改動原封不動；再做一次什麼都不變。
  - `internal/workbench`（真的 git 與本機 bare origin）：資料夾在 main、`origin` 的 develop 多一個設定 commit 時，`tree` 說出分支、少 1 個、名冊不同；有會在開時 `busy`；帶過去之後在 develop、名冊是新的、等著接續的會保存了舊的三個角色，再按一次沒事；main 有自己的 commit 時 `ahead`、人的改動會被蓋掉時 `switch`，兩種都留在 main；沒有整合分支的專案不比較。新專案做完停在 develop。
  - `internal/council`：第一次開會存下名冊、接續不覆蓋；`PlanRoster` 坐原本的角色、模型與想多深照現在的、拿掉的角色保留自己的、換 provider 時改用名冊的、上限與模型照現在的、專案名冊不見時用存下的、讀不懂時說是哪個檔；`KeepRosters` 只存給還能接續、還沒存過、有狀態的會；寫文件、重讀、規則、清單、出處的步驟拿 30 分鐘，發言、對辯、裁定、主持人拿 10 分鐘，議題代號不算；名冊的時限預設與「不比一般的短」。
  - `cmd/awkit`：`--resume` 讀保存的名冊、`--roster` 優先、沒保存的讀專案的。
  - `internal/provider`、`internal/codexcli`：`codex exec` 的參數、暫存資料夾、答案與用量、舊版 codex 少的選項、想多深、登入放在哪裡、失敗的訊息只說一次、停下與逾時；`Named("codex")`。`internal/config`、`internal/council`：codex 的名冊與濃縮。
- 網頁：提示的文字與每種拒絕的白話（7 個）；Codex 在名冊與濃縮的檢查。
- 真的 Codex（0.177.3，這台電腦的登入）在 repo 外的暫存專案問一題：參數被收下、找到登入；擁有者的 Codex 帳號沒有額度，回的是「Your workspace is out of credits」，`awkit calls` 記成 `error`、金額不明。
- 真的 `awkit ui`（`fix1/wb/check.sh`，照 beta-tennis 的樣子排的專案：資料夾在 main 有四個角色、本機 bare origin 的 develop 多兩個設定 commit 有十個角色、一場停在失敗的會；自己的工作台設定檔），1366 與 390 兩種寬度、三種情況，74 項全過：
  - 開新規劃頁：提示說資料夾在 main、少了哪些設定；「誰會參加」是四個角色加主持人。按「切到 develop 並更新」：通知出現、提示消失、變成十個角色；資料夾在 `origin/develop` 上；那場會存下四個角色；會的文件還在資料夾裡。
  - 設定頁：沒有提示；十個角色；「誰來回答」有 Codex，選了之後模型寫「預設（Codex 自己決定）」、想多深是 Codex 的五個（整場與每個角色）；「一次寫文件最多等多久」預設 1800。
  - main 有自己的 commit：按了之後說「main 上有 develop 沒有的 commit……先用 PR 把它們合併進 develop」，附原文；資料夾留在 main、檔案還在。
  - 有會在開：按鈕停用，說「議會正在開會，先暫停才能切換」。
  - 兩種寬度都沒有超出畫面；除了拒絕時瀏覽器自己記的那一行 409，沒有 console 錯誤。
- 沒做：真的開一場會。擁有者會用這個版本自己接續他的會。

### 會議頁的狀態（同一天的第二個回報）

擁有者看著接續中的會：「第一輪 8 個議題都談完了沒錯，但現在正在接續討論後續不是嗎？那狀態是不是應該正確更新？或者看怎麼表示更適合」。頁面寫「停住了」「第 1 / 8 題」，八張議題卡都是「談完了」，說明是固定的「常見的是 Claude 暫時沒回應或用量到了上限」。

**原因。** 議題談完之後，會還有三段：排工單、讀出處，以及隨時可能發生的「照擁有者的話重審」（擁有者說的話碰到已經定案的事：裁定的角色把全部決策重看一次，負責的角色重讀受影響的文件）。`live.json` 只有「第幾題」（談完是 0），沒有「在哪一段」；頁面把 0 夾成 1，寫成「第 1 / 8 題」。重審進行中，`live.json` 還停在上一個存檔點，頁面看不出議會在重審。停住的說明不看原因，逾時也寫成「Claude 暫時沒回應」。

**做法。**
- `live.json` 多兩個欄位：`phase`（`agenda` 排議程、`questions` 問擁有者、`topics` 逐題、`owner` 照擁有者的話重審、`worklist` 排工單、`sources` 讀出處）與 `words`（重審中的那幾句話的編號）。會議進入每一段時寫；重審開始時寫 `owner` 與那幾句話，重讀文件時更新步驟；結束（開完、停住、暫停）時保留最後一段，頁面才說得出停在哪裡。
- 頁面照段落說「在哪裡」：逐題時「第 n / N 題」；重審時「照你的 17 句話重審」；排工單、讀出處各自的說法。沒有 `phase` 的舊紀錄：題號是 0 而且議題都談完了，寫「議題都談完了」，不再寫「第 1 / 8 題」。規劃清單的同一處也一樣。
- 議題卡片後面多一張「這一段」的卡（重審、排工單、讀出處），議會在那一段時預設選它，有進行中／停在這裡的樣子；選了它，下面說這一段在做什麼（重審時列出那幾句話），以及這一段的經過（不屬於任何議題的發言：擁有者的話、重審、工單清單）。這些發言不再被算進最後一題。
- 停住的說明照原因說：逾時說哪一種上限、到設定頁哪一格調高；用量或額度用完說等額度恢復；其他的說原因在原文裡。說明前面先說停在哪一段。

**不做的。** 不改會議本身的流程與步驟；只讓它說出自己在哪裡。

**和設計不同、或設計沒寫到的。**
- 重審之後重排工單（`work list after the owner …`）不經過存檔點，`live.json` 原本會一直說「重審」；重審做完回到原本那一段，重排工單時寫它的步驟。這是測試抓到的。
- 議題開始之前、不屬於任何議題的話（例如排完議程時說的）照舊歸在第一題；議題開始之後才歸到「議題談完之後」。會議經過的分頁最後多一張「議題談完之後」。

**驗證。**
- Go（含 race）：`live.json` 在排議程、第 1、2 題、排工單時的 `phase` 與題號；會開完之後擁有者說話、接續時重審失敗：重審中是 `owner` 與那句話、題號 0，停住後仍是 `owner`、原文有逾時；再接續：重排工單時回到 `worklist`、結束時不是 `owner`。工作台把 `phase` 與 `words` 傳給頁面。
- 網頁：在哪一段的說法（逐題、重審、其他段落、題號 0 不再是第 1 題）、哪些段落在議題之後、停住的原因（逾時、用量、其他）與停在哪裡、話的編號範圍、`byTopic` 的分組。
- 真的 `awkit ui`，用擁有者 beta-tennis 那場會的複本（8 題都談完、19 句話、W3–W19 的重審逾時），1366 與 390，三種情況 96 項全過：
  - 新的 `live.json`（有 `phase`）停在重審：清單與側欄寫「照你的 17 句話重審」，沒有「第 1 / 8 題」；第九張卡「停在這裡　照你的話重審 W3–W19」，預設選它，下面列出 17 句話與「議題談完之後的經過」；說明是「停在「照你的話重審」（W3–W19）。有一次呼叫超過了時間上限……一次寫文件最多等多久」，沒有「Claude 暫時沒回應」。
  - 擁有者現在那份舊的 `live.json`（沒有 `phase`）：側欄寫「議題都談完了」，清單不寫題號，第九張卡「議題談完之後的部分」。
  - 重審進行中：「開會中」、卡片「進行中」、說誰在想。
  - 點第 8 題回到它的圓桌與經過，並有「回到……這一段」。

### 模型與「想多深」從各家的清單選（同一天的第三個回報）

擁有者看到 Codex 的模型是要自己打字的框：「正確查清楚調整成下拉式選單阿」，「誰來寫程式」的 Codex 也是。

**查到的。**
- Codex 有自己的模型清單：`codex debug models` 印出它（JSON，不問模型、不花錢），每個模型有代號、名稱、說明、是否在清單上顯示（`visibility`）、預設的想多深，以及它收的想多深（`supported_reasoning_levels`）。2026-12-14 這台電腦的 codex 0.177：9 個顯示的模型（gpt-6.3-astra 等），想多深是 `low`、`medium`、`high`、`xhigh`、`max`、`ultra`，有的另有 `persistent`，每個模型不同，**沒有 `minimal`**。awkit 寫死的 `minimal`…`xhigh`（`agent.codexEfforts`，以及這個 PR 的 `codexcli.Efforts`）是舊的，會擋掉現在模型的 `max`、`ultra`。
- agy 的清單：`agy models`，一行一個「代號<Tab>名稱」（同樣不問模型）。
- Claude CLI 收的是別名（`sonnet`、`opus`、`haiku`），頁面原本就是下拉選單。

**做法。**
- `codexcli.Models`、`agycli.Models` 讀這兩份清單。工作台 `GET /api/models` 給頁面兩家的清單：模型、名稱、說明、預設的想多深、收的想多深、是否隱藏；讀不到時說原因（沒裝、沒登入、逾時）。結果在工作台裡留 10 分鐘，`?fresh=1` 重讀。
- 頁面上每個選 Codex 或 agy 模型的地方都改成下拉選單：議會（整場與每個角色）、執行者與其他角色、濃縮教訓。第一個選項是「預設（X 自己決定）」，接著是清單上顯示的模型（名稱與代號）；設定檔裡已經寫的、清單上沒有的值照樣列出，標「不在清單上」，不會被悄悄換掉。讀不到清單時退回打字的框，並說為什麼。
- Codex 的「想多深」照選到的模型給它收的；沒選模型（Codex 自己決定）時給全部顯示的模型都收的。換了模型、原本的想多深新模型不收時，說出來（不自動改）。
- 伺服器的檢查不靠網路與 CLI：Codex 的想多深接受它用過的全部說法（`minimal`、`low`、`medium`、`high`、`xhigh`、`max`、`ultra`、`persistent`），某個模型收不收由 codex 決定；頁面只給那個模型收的。

**驗證。**
- Go（含 race）：`codexcli.ReadModels` 用 codex 0.177 的清單（照它的優先順序、隱藏的標出、沒有代號的略過、每個想多深 awkit 都收）、舊 codex 沒有 `debug models` 時說原因；`agycli.ReadModels` 用 agy 1.5.29 的輸出（Windows 換行、抓取中的那行略過）、沒登入時說原因；`/api/models` 十分鐘內不重讀、`?fresh=1` 重讀；`max`、`ultra` 在執行者、解衝突者與名冊都收，`huge` 不收；掃 repo 的測試列入兩個讀清單的地方。
- 網頁：Codex 一個模型的想多深、沒選模型時全部顯示的模型都收的、清單沒有的模型與讀不到清單時退回 awkit 收的全部；隱藏的模型不列。
- 真的 `awkit ui`，這台電腦真的 codex 0.177 與 agy 1.5.29（只列清單，不問模型），1366 與 390，38 項全過：議會選 Codex 時模型是 codex 清單的下拉選單（第一項「預設（Codex 自己決定）」、`GPT-6.3-Astra（gpt-6.3-astra）` 等、隱藏的不列）；沒選模型時想多深是 low…max；選 gpt-6.3-astra 有 ultra 與 persistent、沒有 minimal；選了 ultra 再換成 gpt-6-luna 會說「gpt-6-luna不收「ultra」」，改成 max 就不說；角色的模型也從清單選、預設跟整場、想多深跟著它的模型；議會選 agy 時是 agy 的清單；「誰來寫程式」的 Codex 模型也是下拉選單，頁面上沒有要打字的 Codex 模型。PATH 上沒有 codex 與 agy 時：模型變回打字的框，並說「讀不到 Codex 的模型清單（the codex CLI is not on the PATH）」。

### 停下會議要立刻（同一天的第四個回報）

擁有者要停下正在照他的話重讀文件的會：「為什麼現在停個議會需要等那麼久? 這不是立即的事嗎?」

**原因。** 會議頁唯一的停止是「暫停」：寫一個標記，會議在下一個存檔點看到才停，也就是正在答的角色都答完之後。重審後三個角色同時重讀文件，每一個最多可以跑 30 分鐘（寫文件的時限），所以按了要等到它們全部答完。這是當初為了不浪費已經花下去的 token 定的；但停下是人要它「現在」停，不能讓人等。

**做法。**
- `council.StopNow(root, plan)` 寫另一個標記（`stop-now`）。開會的程序每半秒看一次，看到就取消它的 context：進行中的 AI 呼叫（claude、codex、agy 或 API）跟著被取消，會議照平常停下的路寫好紀錄、會議記錄與 `live.json`：狀態是 `paused`，說明「照你的意思立刻停下：進行中的 N 個呼叫作廢，接著開會時重問」。已經答完、記住的不會丟；呼叫紀錄上被取消的那幾筆是 `stopped`（不是錯誤）。接著開會時把標記拿掉。
- 終端機：`awkit plan pause <plan> --now`。
- 工作台的停止：`POST …/pause` 帶 `{"now": true}` 時寫這個標記，等開會的程序自己停（最多 10 秒）；到時候它還在，就結束它和它叫起來的所有程序（`Kill`，和停下工作同一個），會議變成「中斷了」，接著開會照樣可以繼續。
- 會議頁：開會中的主要按鈕是「立刻停下」，旁邊說「進行中的回答會作廢，已經答完的都留著」；另一個「這一段說完再停」是原本的暫停，省 token 用。

**驗證。**
- Go：在一次呼叫進行中叫停（那次呼叫要等到被取消才回來），會議 0.2 秒內停住、回傳暫停、`live.json` 是 `paused`、`stopped_now`、作廢 1 個、題號照舊；那次呼叫的檔案寫著被取消；接著開會只重問那一步、前面的不重來、標記拿掉、結束時不再說立刻停下。工作台：會議看到標記自己停下時回「now」、不結束程序；不理會的會議在等待時間後結束它的程序、變成「中斷了」；沒在開的會拒絕。
- 真的 `awkit ui`，用擁有者那場會的複本與一個替身的開會程序，1366 與 390，28 項全過：開會中有「立刻停下」與「這一段說完再停」；替身照標記停下時 0.4 秒內頁面寫「會議停下了」與「進行中的 3 個回答作廢」；替身不理會時 10 到 11 秒後工作台結束它，頁面寫「中斷了」；兩種都有「接著開會」。
- 擁有者的會是在這之前由我手動結束的（`taskkill /T`，開會的程序和它的 3 個 claude 呼叫）。

### 狀態只有一個來源（同一天的第五個回報）

擁有者按了「立刻停下」之後，會議頁說「中斷了」，側邊欄與規劃清單還是「開會中」：「狀態不是應該讀同一個來源有 SOT 嗎? 怎會顯示不一樣?」

**原因有兩個。**
- **頁面沒被告知要重讀。** 伺服器只有一個地方決定會議的狀態（`meetingOf`），清單與會議頁都讀它；開會的程序不在了，它就說「中斷了」。但串流只看檔案：程序不在了不會改到任何檔案（`live.json` 還寫著開會中），所以頁面沒被告知。會議頁是打開時才讀的，清單與側邊欄是更早讀的，停在舊的答案。核可、設定的修改、放上 GitHub、執行（心跳）與 AI 呼叫（進行中或中斷）也一樣，都是伺服器從「程序在不在」推出來的。
- **會議沒有自己停下。** 開會的程序有看到停止的標記，也取消了進行中的呼叫，但 Windows 上的 `claude` 是 npm 的 `.cmd`，它再叫起 node：取消只結束了 `.cmd`，node 還在答、拿著輸出，呼叫回不來，會議就卡住。10 秒後工作台只好結束整個程序樹，會議沒機會寫下「暫停」，所以是「中斷了」，而不是「立刻停下了」。

**做法。**
- **串流也看伺服器推出的狀態**（`stream.go` 的 `derived`）：
  - 每個區塊除了檔案，也算進 API 會說的狀態，用的是同一個函式：每個規劃的會議與核可（`meetingOf`、`approvalOf`）、設定的修改（`applyOf`）、放上 GitHub（`connectOf`）、執行是否還在跑（`engine.ReadRun` 的心跳）、這兩天每個留下呼叫紀錄的程序在不在。
  - 程序不在了，區塊就變，每一頁都重讀伺服器的同一份答案：側邊欄、清單、會議頁說的一樣。
- **呼叫 AI 的 CLI 被取消時，連同它叫起的程序一起結束**（`provider.runProgram`，claude、codex、agy 共用）：
  - 用 `util.RunWithChildren`：Windows 上放進 job object，取消時整個 job 結束；其他系統逐一結束它底下的程序。
  - 再加 `WaitDelay` 3 秒，防程序已結束、輸出卻還被拿著。
  - 引擎的 agent 原本就這樣跑，議會與單問的呼叫沒有。

**驗證。**
- Go（含 race）：
  - 一個會再叫起子程序、子程序拿著輸出的假 CLI，取消後呼叫 1 秒內回來，子程序也不在了。用原本的跑法，這個測試 15 秒還回不來而失敗。
  - 串流：會議的程序不在了，不改任何檔案，串流也送出 `meeting`，清單與會議頁都說「中斷了」；一個呼叫的程序不在了，送出 `calls`。拿掉這次的改動，串流什麼都不送而失敗。
