# 開工前的檢查：說對、說中文、做得到

> **狀態：完成，等合併。** C1 = #354。

工作台的執行頁與健康檢查頁，把 `awkit doctor` 的每一項檢查說給人聽：哪一項、查到什麼、怎麼處理；頁面做得到的處理，就在頁面上做。

- [`design.md`](design.md)：怎麼做
- [`tasks.md`](tasks.md)：工作項目，一項一個 pull request

## 擁有者說的（2026-12-15）

執行頁「沒有在工作」的截圖：

> 開工前的檢查有 1 項沒過，先處理它們。
>
> 「Git Status」沒過，通常是專案資料夾有還沒 commit 的變更……
>
> **Agent image** awkit-agent:34a588e063b0 is not built: awkit image build builds it. Or, to run the agents on this computer instead, with no isolation of its files and network, set isolation: host in .ai/config.yaml

> 你做的品質實在很爛

## 錯在哪

1. 「Git Status 沒過」那句是寫死的：只要有一項沒過就出現。那次沒過的是執行環境（Agent image），Git Status 是過的。
2. 「有 1 項沒過，先處理它們」。
3. 每一項的名稱與說明，是 `awkit doctor` 寫給終端機的英文，頁面原封不動搬上來。健康檢查頁底下還寫著「各項檢查的說明目前是英文」，是明知的欠債。
4. 說的處理方法是終端機的指令（`awkit image build`、`awkit reset`）。頁面把「開始工作」擋住了，卻沒給一條在頁面上走得通的路。

## 進度

| 項目 | 狀態 | Pull request |
|---|---|---|
| C1 檢查說得對、說中文、做得到 | 完成，等合併 | #354 |
