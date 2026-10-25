# INDEX

- round2-snapshot-and-budget.md — 2 回目で巡回後 93〜101MB、Release 起動後 98 → 78MB。状態復元ごと止める案は窓が開かなくなるため棄却
- round1-artwork-and-windowing.md — 1 回目で巡回後 206/219MB → 110/93MB。untagged の増加は Go 由来ではなかった。強制終了後の起動ではウィンドウ復元スナップショットで +19MB
- baseline-footprint.md — 巡回後 205〜240MB を再現。アルバム一覧はアートワーク展開（CG raster＋CoreAnimation 約 120MB）、曲一覧は LazyVStack が全行のビュー構造を保持（MALLOC 約 110MB）＋ untagged 増
