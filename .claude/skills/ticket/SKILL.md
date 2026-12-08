---
name: ticket
description: 補一張工單：照格式寫內文（Summary、Scope、Acceptance Criteria、Testing Requirements 與 awk-ticket 區塊），再用 awkit create-task 建立。一批新工作用 awkit plan；只補一張、或 post-mortem 與發版檢查要開票時用這份。
---

# Ticket

工單是一個帶 task 標籤（預設 `ai-task`）的 GitHub issue。`awkit run` 只做已經存在的工單，不自己開。一批新工作由 `awkit plan` 規劃，核可之後由它建立；單獨補一張時，照這份寫內文，再用 `awkit create-task` 建立。

## 1. 寫內文

把內文寫進一個檔案，例如 `.ai/state/tmp/ticket.md`。不要直接 `gh issue create`：`awkit create-task` 會先檢查內文，不合格就不建立。

內文必須有：

- `## Summary`
- `## Scope`
- `## Acceptance Criteria`（至少一個 `- [ ]` checkbox）
- `## Testing Requirements`
- 一個 `yaml awk-ticket` 區塊：工作流程從這裡讀這張工單給哪個 repo、要等哪些工單先完成、會動到哪些路徑、風險多高

模板：

````markdown
## Summary
<一句話說清楚要做什麼>

## Scope
- <列出要改、要加的功能點>

## Acceptance Criteria
- [ ] <描述預期行為，而非測試函數名稱>
- [ ] <描述邊界條件處理>
- [ ] Unit tests added for new functionality
- [ ] Existing tests updated if modifying functionality
- [ ] All tests pass

## Testing Requirements
- New features MUST have corresponding unit tests
- Modified features MUST have updated or new test cases
- Test coverage should cover happy path and error cases

```yaml awk-ticket
schema: 2
repo: backend
depends_on: [12, 15]
paths:
  - "backend/internal/match/**"
  - backend/docs/match.md
risk: medium
```
````

### `yaml awk-ticket` 區塊

| 欄位 | 必填 | 說明 |
|------|------|------|
| `schema` | 是 | 固定寫 `2` |
| `repo` | 是 | `.ai/config.yaml` 裡的 repo 名稱，或 `root`（repo 根目錄）。執行者依它決定在哪裡工作、跑哪一組 verify 指令 |
| `depends_on` | 否 | 必須先完成的 issue 編號清單。沒有就整行省略 |
| `paths` | 是 | 這張工單會新增、修改或刪除的檔案，寫成 glob（見下方） |
| `risk` | 是 | `low`、`medium` 或 `high`（見下方） |
| `severity` | 否 | `P0`、`P1`、`P2` 或 `P3` |
| `release` | 否 | `true` 表示 PR 送往 release 分支；只有 `repo: root` 的工單可以設 |
| `allow_script_changes` | 否 | `true` 才允許執行者修改工作流程自己的檔案（見下方） |
| `allow_parent_changes` | 否 | `true` 才允許 submodule 的工單修改 submodule 以外的檔案 |
| `allow_secrets` | 否 | `true` 才允許 diff 中出現被判定為敏感資訊的內容 |

區塊會被嚴格讀取，內文其他地方的文字不會被當成設定：

- 一張工單只能有一個區塊。未知或拼錯的欄位、讀不懂的值、設定檔裡沒有的 repo，都會讓這張工單被拒絕。`awkit create-task` 在建立前就會擋下；如果是直接在 GitHub 上寫壞的，`awkit run` 輪到它時會在 issue 留言說明原因、加上 `needs-human-review` 標籤，那張工單等你處理，其他工單照做。
- `depends_on` 裡的每個 issue 都以 completed 關閉後，這張工單才會開始。工單依編號由小到大處理，還在等的工單會被跳過。
- 被依賴的 issue 必須已經存在，寫它的實際編號。它如果以 not planned 關閉，這張工單永遠不會開始；所有待做的工單都在等時，`awkit run` 以 `blocked_by_dependencies` 結束。

**`paths`** 從專案根目錄寫起，資料夾之間用 `/`：

- `*` 是同一個名字裡任意的字（包括 `.` 開頭的名字），`?` 是一個字，`**` 單獨成一段時是任意層資料夾（也可以是零層）。其他寫法（`[...]`、`{a,b}`、開頭的 `!`）一律拒絕。
- 不以 `/` 或 `./` 開頭、不以 `/` 結尾，不寫 `.`、`..`、反斜線。整個資料夾寫成 `backend/**`。
- repo 不是 `root` 時，每一條都要在那個 repo 的資料夾裡（`backend/...`）；`allow_parent_changes: true` 的工單例外。
- 可能包括工作流程自己的檔案（見下方 `allow_script_changes`）的路徑，要那張工單設了 `allow_script_changes: true` 才行。`**` 與 `*.md`（包括 `CLAUDE.md`）都算。
- 最多 50 條，每條最多 256 字，不能重複。寫得越窄越好：路徑沒寫到的，這張工單的工作就不該動。同時在做的兩張工單，路徑有交集就不會一起開始。

**`risk`** 是這張工單的工作做錯時代價多高：動到資料庫 schema 或 migration、認證、授權、密碼學、CI 或建置、相依套件，或會刪除檔案或資料、是發版的，寫 `high`；只動文件或測試的寫 `low`；其他寫 `medium`。

撰寫要點：

- **Acceptance Criteria 描述意圖**（預期行為），不是精確的測試函數名稱；測試怎麼命名、怎麼組織由執行者決定。審查時每一條都要對應到一個實際跑過的測試。
- **`repo` 一定要填對**：填錯會讓執行者在錯的地方工作，或讓工單被拒絕。
- 工單要能獨立讀懂：需要參考的文件，寫出路徑，讓執行者自己去讀。

**`allow_script_changes`**：awkit 預設會拒絕執行者對工作流程自己的檔案的修改——整個 `.claude/`（規則、技能、subagent、設定）、整個 `.ai/agent/`（代理的映像從它建）、`.ai/config.yaml`、`.ai/roster.yaml`、`CLAUDE.md`、`AGENTS.md`、`.mcp.json`——因為這些檔案決定 agent 怎麼被派工與審查。只有當工作本身就是要修改它們時，才在區塊裡加上：

```yaml
allow_script_changes: true
```

## 2. 建立

```bash
awkit create-task \
  --title "[feat] <簡短標題>" \
  --body-file .ai/state/tmp/ticket.md
```

- `--title` 必填，用專案的 commit 格式（`[type] subject`）。
- `--dry-run` 只檢查內文並印出將執行的 `gh` 指令，不建立 issue。
- 成功時輸出 `Created Issue #<N>`。issue 會帶 task 標籤，下一次 `awkit run` 就會做它。
- 一次建立多張有依賴關係的工單時，先建立被依賴的那張，拿到編號後再寫依賴它的工單的 `depends_on`。

## 3. 被拒絕時

- 內文缺 section、沒有 checkbox、沒有區塊或區塊有誤：指令以非零結束並說明原因，修正後重跑。
- 建立後不需要再做任何登記；issue 本身就是唯一的工作來源。

## 舊格式的工單

`schema: 1` 的區塊是加上 `paths`、`risk` 之前的寫法：GitHub 上已經有的這種工單照常可以做，路徑當成沒宣告（可能動到任何檔案，所以和其他工單不會同時做）、風險當成 `medium`，每次交給執行者都會在事件紀錄留下一筆 `ticket_schema_v1`。新的工單一律寫 `schema: 2`，`awkit create-task` 會拒絕 `schema: 1`。schema 1 的讀法在 schema 2 首次發佈後的第二個版本移除；要讓舊工單改用 schema 2，直接編輯 issue 內文，補上 `paths` 與 `risk`、把 `schema` 改成 `2`。

區塊出現之前建立的工單沒有 `yaml awk-ticket` 區塊。它們仍然可以做：awkit 照舊從內文讀（`- **Repo**: backend`、`## Constraints` 下的 `allow-script-changes` 等），沒有依賴關係，並在事件紀錄裡留下一筆 `deprecated_path`。新的工單一律要有區塊；要讓舊工單改用區塊，直接編輯 issue 內文加上即可。
