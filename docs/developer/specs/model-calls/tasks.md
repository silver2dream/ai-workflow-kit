# AI 呼叫紀錄 — Tasks

設計：[`design.md`](design.md)

- 一項一個 pull request，含測試與文件。
- 介面要在真的 `awkit ui` 上點過，至少兩種寬度。
- 用真的 CLI 量格式、或在擁有者的專案真的跑之前，先問擁有者。

---

- [x] M1 呼叫紀錄與 `awkit calls`
  - `internal/calls`：`start`、`call` 紀錄，`For` 放在 `context` 裡，一個程序一個檔，遮罩。
  - 兩個入口：`agent.Runner.Run` 寫紀錄，`calls.Ask` 包住 `provider.Ask`。
  - 每一個呼叫的地方都經過入口：
    - 引擎的各角色、分診、判讀者、讀者、白話指令、`classifier eval`。
    - 議會、提煉、`provider try`。
    - 多模型審查改走 `provider.Claude`。
  - 沒存提示詞與回答的地方，存到 `.ai/state/calls/bodies/`。
  - 掃 repo 的測試：入口以外不能呼叫 AI。
  - `awkit calls list|show|stats|prune`，都有 `--json`。
  - 文件：使用說明、架構圖。
  - 做完了（2026-12-09），`design.md` 的「實作（M1）」寫了和設計不同的地方。
  - 完成：#342
- [x] M2 工具使用
  - claude 改用 stream-json，讀出每個工具；codex 的 events、agy 的 checked 紀錄也轉成 `tool` 紀錄。
  - `awkit calls show` 列出工具，`stats --by tool`。
  - 先量 stream-json 的格式（design.md「待量」）。
  - 做完了（2026-12-14），`design.md` 的「設計與實作（M2）」：邊跑邊寫、工作台的工具清單與正在用的工具、依工具／指令／檔案加總、四種規則。
  - 完成：#351
- [x] M3 工作台（先於 M2 做：擁有者要先看到）
  - 「AI 呼叫」頁：加總、清單、篩選、一次呼叫的明細。
  - 會議頁：花費、時間、現在在做哪一步、每一步花多少。
  - 執行頁與工單側欄的用量連到這一頁。
  - 做完了（2026-12-14），`design.md` 的「實作（M3）」。
  - 完成：#345
