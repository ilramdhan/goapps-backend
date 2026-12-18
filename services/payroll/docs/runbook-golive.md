# Payroll — runbook go-live (initial load production, gladi 202612, go-live 202701)

Bahan T028i/T028j (D-62 hibrida). Hanya perintah dan placeholder: **tanpa** NIK, nama, nominal, atau password.
Password diambil dari password manager (`goapps/<env>/postgres/<role>`), bukan diketik di berkas.
Setiap baris `payroll-sync|report|mailer|recon <sub> -flag` di berkas ini sudah dicocokkan dengan `-h` CLI (T028v).

Placeholder: `<ENV>` (staging|production), `<NS>` (namespace), `<TAG>` (tag image payroll), `<CID>` (company id
MGT di DB target), `<DUMP>` (folder spool lokal IT), `<N_*>` (jumlah baris dari `check_spool.sh`), `<HOST>`.
Keputusan D-68 (ACCEPTED 2026-11-14): production hanya data riil (dump sesudah close Oracle 202612); gladi 202612 di **staging**
dengan absensi dummy (D-64); recon 202701 di **DB salinan** production. `sync dummy-period`/`dummy-janbase` menolak
`APP_ENV=production` (T028w).

## 0. Prasyarat

- Branch payroll sudah di `main` (T028n), image `ghcr.io/mutugading/payroll-service:<TAG>` ada, staging hijau (T028h).
- `<TAG>` sama untuk Deployment dan semua Job CLI (Job membawa `deploy/grants.sql` + `check_ready.sql` dari image).
- `expect_version` = nomor migrasi terakhir di image (`ls services/payroll/migrations/postgres | tail -1`).
- HRIS: karyawan JAKARTA `sts_payroll=1` (D-59 (1), tindakan tim HRIS). Cek sebelum `sync att` JAKARTA.
- **Dua akun API: maker ≠ checker (D-80 (5), T033o).** Pengguna yang meng-commit run tidak boleh approve/close periode yang
  sama, juga bukan admin: API menjawab 403 `PERMISSION_DENIED` dengan `details.reason = maker_checker` dan menulis audit
  `PERIOD_APPROVE_DENIED` / `PERIOD_CLOSE_DENIED`. Siapkan di staging **dan** production sebelum gladi/go-live: akun **maker**
  (`payroll.run.dryrun.execute`, `payroll.run.salary.commit`) dan akun **checker** (`payroll.period.salary.approve`,
  `payroll.period.salary.close`), keduanya dengan scope divisi yang diproses (`$TOKEN_MAKER` / `$TOKEN_CHECKER` di langkah 4.3
  dan 5.1). Run ulang (supersede) memindahkan maker ke pengguna yang meng-commit terakhir; Reopen tidak mengubahnya.

## 1. Urutan deploy (sekali per environment, `P/docs/database.md` §Urutan)

1. **Secret** (T028s): blok `payroll-db-secret`, `payroll-pii-secret`, `payroll-oracle-sync-secret`,
   `payroll-smtp-secret`, `payroll-report-config` dari `goapps-infra/base/secrets/secrets-template.yaml`.
   `OWNER_USER` **harus `payroll_migrator`** (login; `payroll_owner` NOLOGIN), `OWNER_PASSWORD` = password
   `payroll_migrator` (perbaikan template: T028u2). `APP_PASSWORD` = nilai di userlist `pgbouncer-vps`.
   Kunci PII production dibuat sekali dan disimpan di password manager: kunci hilang = data PII tidak terbaca.
   ```sh
   kubectl get secret -n <NS> payroll-db-secret payroll-pii-secret payroll-oracle-sync-secret payroll-smtp-secret payroll-report-config
   kubectl get secret -n <NS> payroll-db-secret -o jsonpath='{.data.OWNER_USER}' | base64 -d   # harus payroll_migrator
   ```
2. **Bootstrap** (DBA, sekali per cluster): `deploy/bootstrap.sql` sebagai superuser (role, `payroll_db`, schema).
   ```sh
   psql "postgres://<superuser>@<HOST>:5432/postgres?sslmode=require" -v ON_ERROR_STOP=1 -f services/payroll/deploy/bootstrap.sql
   ```
   Lalu set password login role (`payroll_migrator`, `payroll_app`, `payroll_etl`, `payroll_recon`) dari password manager.
   `payroll_ro` adalah grup NOLOGIN (T033g2). Cluster yang di-bootstrap sebelum T033g2 (staging) perlu diubah sekali sebagai DBA:
   `ALTER ROLE payroll_ro NOLOGIN; CREATE ROLE payroll_recon LOGIN INHERIT PASSWORD '<pw>' CONNECTION LIMIT 5 IN ROLE payroll_ro;`
   `ALTER ROLE payroll_recon SET search_path = payroll, pg_catalog; ALTER ROLE payroll_recon SET default_transaction_read_only = on;`
   `GRANT CONNECT ON DATABASE payroll_db TO payroll_recon; REVOKE CONNECT ON DATABASE payroll_db FROM payroll_ro;`, lalu
   sekali `scripts/fix/t033g2_audit_scrub.sql` sebagai `payroll_migrator` sesudah langkah 3 (D-77 (2b), idempoten, tidak bisa
   dibatalkan: `pg_dump -t payroll.pyr_audit_log` dulu). Rilis bersama T033g3 (secret/Job recon & skrip gladi masih `payroll_ro`).
3. **Job `payroll-migrate`** (migrate up + grants.sql, satu Job):
   ```sh
   kustomize build services/payroll-service/overlays/<ENV>/jobs | sed "s|IMAGE_TAG|<TAG>|" \
     | yq 'select(.metadata.name == "payroll-migrate")' | kubectl apply -f -
   kubectl wait -n <NS> --for=condition=complete job/payroll-migrate --timeout=10m
   kubectl logs -n <NS> job/payroll-migrate --all-containers
   ```
   Gagal di grants karena `lock_timeout`: hapus Job lalu jalankan ulang (migrate up jadi no-op).
4. **PgBouncer** (kalau `pgbouncer.ini`/userlist berubah, wajib sebelum rollout):
   `kubectl rollout restart deploy/pgbouncer-vps -n database && kubectl rollout status deploy/pgbouncer-vps -n database`
5. **check_ready** (read-only, image membawa `/app/deploy/check_ready.sql`):
   ```sh
   psql "postgres://payroll_recon@<HOST>:5432/payroll_db?sslmode=require" -v ON_ERROR_STOP=1 \
        -v expect_version=<N> -f services/payroll/deploy/check_ready.sql > /tmp/check_ready.txt
   grep -c '^FAIL' /tmp/check_ready.txt    # harus 0; selain 0 = berhenti
   ```
6. **Rollout** Deployment lewat ArgoCD (production: sync manual, D-62 (8)), lalu `kubectl rollout status -n <NS> deploy/payroll-service`
   dan `/healthz` sehat.
7. **Data referensi** (sekali, API `payroll.*` admin): `POST /api/v1/payroll/currencies` (IDR),
   `POST /api/v1/payroll/companies` (MGT → catat `<CID>`), `POST /api/v1/payroll/companies/<CID>/divisions` (SOLO, JAKARTA).
   Scope user IT/HR di `pyr_user_scope` diisi admin payroll (D-05/T006a), minimal `<CID>:SOLO`, `<CID>:JAKARTA`.
8. **Akun email + Reply-To HR per divisi** (T028g4, D-69; sesudah langkah 7 karena butuh `<CID>`; sebelum email slip/uji).
   Sebagai `payroll_migrator` (`payroll_app` hanya SELECT pada `pyr_mail_account`, D-62). Alamat nyata dari HR/IT
   lewat variabel, tidak ada di repo. `secret_ref` = NAMA secret SMTP, bukan kredensialnya. Idempoten: ulang = update
   (satu baris aktif per company+divisi). Variabel wajib kosong/hilang = skrip berhenti (exit non-nol, tidak ada perubahan).
   ```sh
   psql "postgres://payroll_migrator@<HOST>:5432/payroll_db?sslmode=require" \
        -v company_id=<CID> -v host=<SMTP_HOST> -v from_address=<FROM> -v secret_ref=<NAMA_SECRET> \
        -v reply_to_solo=<HR_SOLO> -v reply_to_jakarta=<HR_JAKARTA> \
        [-v port=587] [-v from_name='HR MGT'] -f services/payroll/deploy/seed_mail_account.sql
   ```
   Tanpa langkah ini email tetap jalan: Reply-To jatuh ke env `PAYROLL_SMTP_REPLY_TO` (D-69 (3)), jadi langkah ini
   tidak memblokir go-live. Cek: Job `payroll-mailer` dengan `-test-to` (§4.5) → Reply-To di email uji SOLO ≠ JAKARTA.

## 2. Initial load histori (Job `payroll-sync`)

### 2.1 Dump Oracle (IT, read-only, SQL*Plus ≥ 12.2)

**Waktu dump (D-68 (1)(2))**: `salary-legacy` menutup (CLOSED) **setiap** periode yang ada di MAIN/DETAIL dump. Dump
**production** diambil **sesudah close Oracle 202612** (202612 masuk sebagai LEGACY CLOSED; YTD/JAN_BASE 202701 dari LEGACY).
Dump **staging** (gladi) memakai dump yang sudah ada s.d. 202610, sehingga 202611/202612 tetap OPEN untuk engine. Dari folder `<DUMP>`
berisi `spool_one.sql`:
```sh
sqlplus -s <oracle_ro>@<ezconnect> @scripts/oracle-spool/spool_recon_open.sql   # EMP, COMPNT_*, input, IM_VS_STATIC_VALUE (PAYROLLSETUP/EMPTAX), MAIN/DETAIL, rekap, THR, DONE
sqlplus -s <oracle_ro>@<ezconnect> @scripts/oracle-spool/spool_t009d2_e2.sql    # + MGT_PAYROLL_SETUP, FM_EXCHANGE_RATE, FM_DEPARTMENT
scripts/oracle-spool/check_spool.sh <DUMP> open             # semua OK, tanpa KOLOM-RUSAK; catat baris=<N_*>
for t in MGT_PAYROLL_SETUP FM_EXCHANGE_RATE FM_DEPARTMENT IM_VS_STATIC_VALUE; do echo "$t $(( $(wc -l < <DUMP>/$t.psv) - 1 ))"; done
```
`fx-rate`/`cost-group` membandingkan `-expect-rows` dengan baris **terpilih** (IDR→USD BOOK; ber-`DEPT_FIELD_01`),
bukan seluruh berkas: hitung dulu (`awk -F'|'` pada kolom itu) atau jalankan tanpa flag, lalu cocokkan keluaran.
Spool SQL*Plus Windows ber-CRLF: buang `\r` dulu (`awk -F'|' '{sub(/\r$/,"")} ...'`), kalau tidak kolom terakhir (`DEPT_FIELD_01`)
tidak cocok dan hitungan salah. Cara hitung yang teruji: `infra/scripts/local/payroll-initload-gladi.sh` (`N_FX_BOOK`, `N_DEPT`).

### 2.2 Urutan load (dependensi di kode, diuji `tests/etl`)

| # | Langkah | Butuh | Bukti di kode/tes |
|---|---|---|---|
| 1 | `migrate` (master + template + legacy_map) | — | `employees`/`gl-setup`/`salary-legacy` memetakan via `pyr_component_legacy_map` (`component.go` "jalankan master dulu") |
| 2 | `employees` (+ COMPNT_EMP, HM_EMP_DATA opsional) | 1 | FK `pec_*`→`pyr_employee`; `TestETL_Employees` |
| 3 | `inputs` (rule_set 1, static value, attd_days, subsidi, tax_adj, holiday, addition, abnormal, batal) | 1 | P000 wajib ada (`input.go`); **sebelum** 5: baris periode CLOSED yang belum dimuat jadi exception (`TestETL_InputsAfterSalaryLegacyClosed`) |
| 4 | `att-legacy` (snapshot LEGACY) | — | **sebelum** 5: `salary-legacy` menolak periode tanpa snapshot LEGACY (`salary_legacy.go`, `TestETL_SalaryLegacyRuns`) |
| 5 | `salary-legacy` (run LEGACY + periode CLOSED) | 1, 4 | `TestETL_SalaryLegacyRuns` |
| 6 | `att-legacy-fail` (PF/BF dari DETAIL) | 4, 5 | usage "setelah salary-legacy"; `TestETL_AttLegacyFailSkipsPeriodWithActiveRun` |
| 7 | `thr-legacy` | 1, 2 | THR head → `pyr_employee`; `TestETL_ThrLegacy` |
| 8 | `gl-setup` | 1 | `TestETL_GlSetup` |
| 9 | `fx-rate` | — | `TestETL_FxRate` |
| 10 | `cost-group` | 2 | UPDATE `pyr_employee.pe_cost_group`; `TestETL_CostGroup` |

Catatan T033h/T033h3:
- **`grants.sql` wajib di-apply (Job `migrate`) sebelum** `salary-legacy`/`thr-legacy` versi ini: ETL membaca
  `pr_input_hash`/`ptr_input_hash` (checksum sumber per periode/event). Re-run dengan sumber berbeda = exception per periode.
- `att-legacy-fail` wajib `-company`. BF dibalik dengan nominal beras **periode itu** (`PD_BASIS_AMOUNT`), bukan
  COMPNT_EMP saat dump; baris tanpa basis memakai COMPNT_EMP dan dihitung di "A dari COMPNT_EMP" (harus 0 pada dump produksi).
- `gl-setup`: baris Salary/THR Payables tidak lagi dikunci per `MPS_DEPT` (legacy join hanya jabatan+divisi). Beda akun
  antar dept dalam satu grup = exception. Migrasi 000051 menghapus baris PAYABLE ETL lama yang ber-cost group, dan ekspor GL
  hanya membaca PAYABLE tanpa cost group. Jadi di DB yang sudah pernah dimuat: deploy, lalu **jalankan ulang `gl-setup`**
  sebelum ekspor GL (kalau tidak, hasilnya `GL_PAYABLE_UNMAPPED`).
- Selama `sync att`/`att-snapshot`/`dummy-*` berjalan pada satu periode, approve/close/reopen/Commit periode itu
  gagal cepat `RUN_IN_PROGRESS` (run lock): ulangi sesudah sync selesai.
- `att-snapshot` menolak jendela harian yang tanggal terakhirnya < 25. Untuk divisi yang memang tanpa jadwal tanggal 25,
  operator boleh menambah `-allow-no-day25`. Override ini hanya lolos kalau batch daily OK terakhir dimulai sesudah
  26 00:00 WIB. Itu bukti waktu sync, bukan bukti isi HRIS, jadi cek dulu dengan HRIS bahwa tanggal 25 memang kosong.

`prune-excluded` tidak dipakai (cakupan D-35.1/D-43 sudah di `salary-legacy`). `dummy-*` **dilarang** di staging/production.

**`sync employees` dan attachment COMPNT_EMP (D-86 (2), T067a/T067b).** Kepemilikan baris dibaca dari `updated_by`:
- Upsert ETL selalu menulis `updated_by='ETL'`. Baris aplikasi (user id) dengan kunci (company, NIK, divisi, komponen) yang sama
  dengan baris sumber **direbut** ETL: nilainya ditimpa dan barisnya kembali milik ETL (pola sama dengan input, D-77).
- Baris yang tidak ada di sumber di-prune hanya bila `updated_by` = `ETL`/NULL. Baris yang sudah disentuh aplikasi (Put, ganti level)
  jadi milik user dan **tidak pernah di-prune**, walau dihapus di Oracle; HR harus menghapusnya dari aplikasi.
- Lapor saja: jalankan `sync employees ... -dry` lebih dulu. Seluruh load jalan di transaksi yang di-rollback; baris basi
  (contoh nik/sysid ≤10) dilaporkan sebagai `WARN`, termasuk yang melewati `-max-prune` (run nyata gagal tanpa `-allow-prune`).
  Tidak ada yang tersimpan (tanpa audit, tanpa upsert). Jalankan `-dry` sebelum run produksi dan periksa daftarnya.
- `-dry` **selalu exit 0** walau run nyata akan gagal: baca baris `WARN DRY: akan gagal tanpa -allow-prune`, bukan exit code. Keluaran
  `dst=` juga tercetak seolah tersimpan; yang berlaku hanya baris `DRY: tidak ada perubahan`. Dry tetap meng-upsert ±118k baris
  lalu rollback (dead tuples, row lock sementara): jalankan di luar jam commit run.
- Run nyata gagal + rollback bila baris basi > `-max-prune` (default 50 per divisi) **atau** satu karyawan kehilangan semua
  attachment ETL (walau di bawah 50; mis. HR sah menghapus semua komponen satu NIK di Oracle): periksa daftarnya, lalu `-allow-prune`.
- Audit `ETL_PRUNE_COMPNT_EMP` menyimpan jumlah + sampel ≤10 `nik/sysid` (`pal_after`); daftar lengkap hanya di keluaran WARN, simpan lognya.
- `sync employees` tidak boleh jalan bersamaan dengan commit run gaji/THR: DELETE tidak memakai advisory lock run (belum ada).
- `check_ready`: policy `pyr_employee_component` 1 → 4 (`p_etl_sel/ins/upd/del`), `expect_policies` naik +3 bila dipakai.
Semua langkah idempoten (ulang = no-op/sumber harus sama); setiap langkah satu transaksi, gagal = rollback langkah itu saja.

### 2.3 Menjalankan di cluster

Job `payroll-sync` membawa `PAYROLL_ETL_DSN` + kunci PII; root filesystem read-only, hanya `/out` yang bisa ditulis.
Render dengan `command` diganti skrip yang menunggu dump disalin lalu menjalankan langkah 1–10 berurutan (`set -e`:
berhenti pada error pertama):
```sh
cat > /tmp/initial-load.sh <<'EOF'
set -eu
until [ -f /out/dump/DONE.LST ]; do sleep 5; done
S=/app/payroll-sync; D=/out/dump; C=<CID>
$S migrate         -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-master <N_MASTER> -expect-template <N_TEMPLATE>
$S employees       -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-emp <N_EMP> -expect-compe <N_COMPE>
$S inputs          -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-addition <N_ADDITION> -expect-abnormal <N_ABNORMAL>
$S att-legacy      -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-rekap <N_REKAP> -expect-add <N_REKAP_ADD> -expect-sch <N_SCH>
$S salary-legacy   -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-main <N_MAIN> -expect-detail <N_DETAIL>
$S att-legacy-fail -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C
$S thr-legacy      -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-main <N_THR_MAIN> -expect-detail <N_THR_DETAIL>
$S gl-setup        -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-rows <N_SETUP>
$S fx-rate         -dir $D -dsn "$PAYROLL_ETL_DSN" -expect-rows <N_FX_BOOK>
$S cost-group      -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-rows <N_DEPT_FIELD01>
echo INITIAL-LOAD-OK
EOF
kustomize build services/payroll-service/overlays/<ENV>/jobs | sed "s|IMAGE_TAG|<TAG>|" \
  | yq 'select(.metadata.name == "payroll-sync") | .spec.activeDeadlineSeconds = 14400
        | .spec.template.spec.containers[0].resources.limits.memory = "4Gi"
        | .spec.template.spec.containers[0].command = ["/bin/sh","-c"]
        | .spec.template.spec.containers[0].args = [load_str("/tmp/initial-load.sh")]' | kubectl apply -f -
POD=$(kubectl get pod -n <NS> -l job-name=payroll-sync -o name | head -1)
kubectl exec -n <NS> $POD -- mkdir -p /out/dump
kubectl cp <DUMP>/. <NS>/${POD#pod/}:/out/dump      # salin semua .psv; DONE.LST ikut, jadi load mulai sesudah cp selesai
kubectl logs -n <NS> -f job/payroll-sync > /tmp/initial-load.log  # simpan lokal; log berisi jumlah & checksum, tanpa NIK
kubectl delete job -n <NS> payroll-sync              # emptyDir (berisi dump gaji) ikut terhapus
```
Limit memori 4Gi khusus initial load: `salary-legacy` memuat seluruh MAIN/DETAIL (±2,4 jt baris) dan kena OOMKilled pada limit template 1Gi (gladi T028i2a).
`DONE.LST` (ditulis spool paling akhir) harus tersalin **terakhir**: kalau ragu, salin dulu tanpa DONE.LST lalu `kubectl exec ... touch /out/dump/DONE.LST`.
Kalau ada `EXCEPTION`: catat jumlah per tabel dan berhenti. Satu-satunya pengecualian yang diputuskan adalah `gl-setup` (paragraf
D-114 di bawah). `-allow-exceptions` pada `thr-legacy`/`cost-group`/`salary-legacy`/`fx-rate` belum punya keputusan, jadi jangan dipakai.

**`gl-setup` dan 4 baris Potongan 74 JAKARTA (D-114 (3)).** Guard ada di kode: tanpa flag, exception apa pun membuat seluruh
`gl-setup` di-rollback dan exit non-nol. `-allow-exceptions` saja ditolak. Flag itu hanya diterima bersama
`-expect-exceptions N`, `-allow-exception-match '<teks>'` (teks persis sesudah `baris N: `), dan `-expect-rows`. Kalau jumlah
atau satu pesan saja berbeda, tetap rollback + exit non-nol. Pilih cabang sesuai isi Oracle saat dump:
- **(a) 4 baris P74 masih ada di Oracle.** Langkah verifikasi:
  1. Jalankan `gl-setup` **tanpa** flag (skrip di atas apa adanya). Hasil yang diharapkan: exit non-nol, `exc=4` (rollback).
  2. Periksa log: tepat 4 baris `EXCEPTION`, semuanya `MGT_PAYROLL_SETUP baris <n>: komponen POTONGAN 74 (JAKARTA) tanpa peta sysid di pyr_component_legacy_map`
     (Staff HO, Driver HO, Solo Asmen, Staff Bandung). Exception lain, misalnya `akun tidak terurai` (3 baris D-114 (1) belum diisi Finance) = **berhenti**.
  3. `-expect-rows` = jumlah baris dump, termasuk 4 baris P74 (1338 pada dump 2026-11-17).
  4. Ganti baris `gl-setup` di skrip dengan:
     ```sh
     $S gl-setup        -dir $D -dsn "$PAYROLL_ETL_DSN" -company $C -expect-rows <N_SETUP> -allow-exceptions -expect-exceptions 4 \
                        -allow-exception-match 'komponen POTONGAN 74 (JAKARTA) tanpa peta sysid di pyr_component_legacy_map'
     ```
     Keluaran yang benar: `exc=4`, baris `DIIZINKAN 4 exception sesuai D-114 (3a)`, exit 0.
  Syarat D-114 (2), `salary-legacy` `exc=0` (bukti P74 tanpa transaksi), sudah dijaga: `salary-legacy` jalan lebih dulu dan
  exception-nya menghentikan skrip (`set -eu`). Cek di log bahwa barisnya memang `exc=0`.
  Flag cabang (a) pada dump tanpa P74 (cabang b) ikut ditolak (0 ≠ 4): hapus flag-nya.
- **(b) 4 baris P74 sudah dihapus di Oracle.** Skrip apa adanya, tanpa flag. Hasil: `exc=0`, `-expect-rows` = jumlah dump (1334 pada dump 2026-11-17).

Simpan log `gl-setup` (baris EXCEPTION + DIIZINKAN) sebagai bukti cabang yang dipakai.
Perilaku ETL yang perlu diketahui operator (T033h4):
- `inputs`: rule subsidi ETL yang tak lagi diturunkan dari MPSP (YN jadi N, baris hilang, spool terpotong) **membuat load gagal + rollback**; kosong total juga gagal. Pakai `-allow-retire` hanya setelah memastikan perubahannya memang di sumber.
- `cost-group`: dept yang hilang total dari `FM_DEPARTMENT` hanya warning, `pe_cost_group` lama dibiarkan (hanya dept ber-group kosong/tak valid/konflik yang di-NULL-kan). Ada exception → rollback kecuali `-allow-exceptions`.
- `thr-legacy`: baris DETAIL dengan `TD_YYMM`/`TD_TYPE`/`TD_DIVISION` rusak bersifat wildcard pada bagian kuncinya: semua event **baru** NIK itu ditahan (exception) sampai sumber diperbaiki. Event yang sudah dimuat (CLOSED) tidak terpengaruh.
- Level template yang pernah disunting di aplikasi tercatat di `pyr_component_template_owner` dan **tidak lagi diisi ETL**; tidak ada jalur melepasnya lewat ETL (ubah di aplikasi).
Langkah gagal → perbaiki penyebab, ulangi seluruh skrip (langkah yang sudah sukses jadi no-op).

## 3. Cek pasca-load (read-only, `payroll_recon`)

```sh
psql "postgres://payroll_recon@<HOST>:5432/payroll_db?sslmode=require" -v ON_ERROR_STOP=1 <<'SQL'
SELECT set_config('app.scopes', '<CID>:SOLO,<CID>:JAKARTA', false);
-- (a) D-65: baris MAIN sintetis D-35.2 ber-psh_emp_type numerik. HARUS 0. Skrip d65_emptype.sql TIDAK dijalankan di sini.
SELECT count(*) AS d65_numerik FROM payroll.pyr_salary_head
 WHERE psh_remarks = '[ETL:SYNTHETIC_MAIN D-35.2]' AND psh_emp_type ~ '^[0-9]+$';
-- (b) log ETL terakhir per tabel: src = dst, ok = true; src dibandingkan dengan <N_*> dari check_spool.sh
SELECT DISTINCT ON (pml_table) pml_table, pml_src_rows, pml_dst_rows, pml_ok, pml_run_at
  FROM payroll.pyr_migration_log WHERE pml_company_id = <CID> ORDER BY pml_table, pml_id DESC;
-- (c) periode LEGACY: semua CLOSED dengan run LEGACY ACTIVE (tanpa nominal)
SELECT pp_division, min(pp_yymm), max(pp_yymm), count(*) FILTER (WHERE pp_status <> 'CLOSED') AS bukan_closed
  FROM payroll.pyr_period WHERE pp_company_id = <CID> GROUP BY 1;
SQL
```
Kriteria: (a) = 0; (b) setiap tabel `pml_ok = t` dan `pml_src_rows` = `<N_*>` (tabel yang di-skip D-35.1 tercatat sebagai
SkippedRows di log Job, bukan selisih); (c) `bukan_closed` = 0 dan `max` = 202612. Hasil (agregat) → ACCEPTANCE L.3.

Validator agregat (T032a, D-72, 08§6 sisi Postgres; read-only, hanya agregat, tanpa NIK/nama/nominal per orang):

```sh
recon validate -company <CID> -yymm-from 201712 -yymm-to 202612 -out validate.json -dsn "postgres://payroll_recon@<HOST>:5432/payroll_db?sslmode=require"
```

JSON memuat Σ detail per (yymm, divisi, T/P) dan Σ tot_tunjangan/tot_potongan/net head per (yymm, divisi), NIK aktif per level,
baris detail LEGACY tanpa `pyr_component_legacy_map`, karyawan tanpa `birth_date`, dan kolom PII non-ciphertext di
`information_schema`. Exit 0 = `unmapped_legacy_lines` = 0 dan `plaintext_pii_columns` kosong; exit 1 = salah satunya dilanggar
(lihat `failures`); exit 2 = salah pakai/koneksi. Id alias D-36 (100/200/101/201 → T70/T71/P70/P71) dihitung terpetakan bila
targetnya punya baris map, dan dilaporkan terpisah di `aliased_d36_components`.

Pembanding dump (T032b, D-72; langkah sesudah query (c)): tambah `-dump <DUMP>` (folder berisi `MGT_PAYROLL_MAIN.psv` dan
`MGT_PAYROLL_DETAIL.psv`, **dump yang sama** dengan yang dimuat `salary-legacy`, bukan dump yang lebih lama/baru):

```sh
recon validate -company <CID> -yymm-from 201712 -yymm-to 202612 -dump <DUMP> -out validate.json -dsn "postgres://payroll_recon@<HOST>:5432/payroll_db?sslmode=require"
```
Dijalankan sebagai Job `payroll-recon` (dump disalin ke `/out/dump` seperti §2.3): naikkan `resources.limits.memory` ke `4Gi`
(template 1Gi mati tanpa keluaran saat membaca MAIN/DETAIL penuh; gladi T028i2a, ±1 menit).

Dump dibaca dengan parser, filter skip D-35.1, dan MAIN sintetis D-35.2 yang sama dengan loader, lalu dibandingkan per (yymm, divisi)
pada Σ detail T/P, jumlah baris detail, Σ head tunjangan/potongan/net (net = tunj - pot - rounding), dan jumlah baris head.
`dump_compare` di JSON: `diffs` (HARUS kosong; satu entri per angka yang beda, `where` = `db_only`/`dump_only` bila periode hanya di satu sisi),
`skipped_d35_1` (periode di luar cakupan D-35.1, dilaporkan sendiri, bukan selisih), `synthetic_main_d35_2` (jumlah MAIN sintetis per periode).
Selisih apa pun membuat exit 1. Keluaran tetap agregat (tanpa NIK/nama/nominal per orang).

## 4. Gladi end-to-end 202612 (staging, ACCEPTANCE L.2)

**Staging saja, bukan production (D-68 (2))**: initial load 2.3 menutup setiap periode di dump sebagai LEGACY CLOSED,
sedangkan run engine menolak periode CLOSED. Maka staging di-load dari dump s.d. 202610 (bukan dump sesudah close 202612),
dan periode 202611 (bila belum riil) + 202612 dibuat sebagai **dummy** klon 202610 (D-64 amandemen D-68). Hasil gladi
membuktikan alur dan Σ bank = Σ net_pay, **bukan** nominal (D-64 (6)). `sync dummy-*` ditolak di `APP_ENV=production`.
Langkah (staging, namespace `<NS>` staging, `APP_ENV` bukan production):

0. **Guard fail-closed (T033a).** `dummy-period`, `dummy-janbase`, dan purge menolak (di fungsi `etl.RunDummy*`, bukan hanya CLI)
   kecuali `current_database()` ada di allowlist **dan** `APP_ENV` bukan production. Isi env Job staging/salinan
   `PAYROLL_DUMMY_DB_ALLOW=<nama DB staging>` (koma untuk lebih dari satu); kosong/tidak diset = semua DB ditolak. Jangan pernah
   mengisinya di Job production. **Awas:** nama DB staging dan production sama (`payroll_db`), jadi allowlist saja tidak
   membedakan keduanya; pembeda kedua adalah `APP_ENV`, yang harus salah satu `development|local|test|staging` (whitelist,
   huruf besar/spasi dinormalisasi; `production`, `prod`, atau nilai lain ditolak). `sync-job.yaml` belum mengeset `APP_ENV`
   (jatuh ke `development`), jadi **set `APP_ENV` Job dari namespace dulu (T028i2c)**. Tambahkan juga
   `PAYROLL_DUMMY_DB_ALLOW=<nama DB staging>` hanya pada Job/overlay **staging** (env container Job `payroll-sync`). Purge default **dry-run** (cetak jumlah snapshot/rows/addition/attd_days, tidak menghapus
   dan tidak menulis audit); hapus sungguhan hanya dengan `-apply`.
1. Absensi dummy dari 202610, berurutan 202611 lalu 202612, per divisi (SOLO dan JAKARTA; `-workdays-delta` bila hari kerja beda):
   ```sh
   # args Job payroll-sync (pola header sync-job.yaml); DSN payroll_etl
   ["dummy-period","-dsn","$(PAYROLL_ETL_DSN)","-company","<CID>","-from","202610","-to","202611","-division","SOLO"]
   ["dummy-period","-dsn","$(PAYROLL_ETL_DSN)","-company","<CID>","-from","202611","-to","202612","-division","SOLO"]
   ["dummy-janbase","-dsn","$(PAYROLL_ETL_DSN)","-company","<CID>","-yymm","202701"]   # hanya bila gladi menjangkau Januari (D-64 (4))
   ```
   Klon snapshot + attd_days + addition (tanpa THR); tanpa konek HRIS, jadi tidak ada `att`/`snapshot` di gladi. Ulangi untuk `JAKARTA`.
   Bersihkan dummy sesudah gladi: jalankan dulu dry-run `dummy-period -purge -owner-dsn "$(PAYROLL_OWNER_DSN)" -to <YYMM> -division <DIV>`,
   periksa jumlahnya, lalu ulangi dengan `-apply` untuk menghapus.
2. Input periode (addition dsb.) tidak perlu diulang: sudah ikut terklon pada langkah 1.
3. Run lewat API. **Maker** (`$TOKEN_MAKER`: `payroll.run.dryrun.execute`, `payroll.run.salary.commit`) menghitung dan commit;
   **checker** (`$TOKEN_CHECKER`, pengguna lain: `payroll.period.salary.approve`) approve. Pengguna yang sama ditolak 403
   `maker_checker` (D-80 (5)):
   ```sh
   curl -sf -X POST "$API/api/v1/payroll/runs" -H "Authorization: Bearer $TOKEN_MAKER" \
     -d '{"yymm":202612,"division":"SOLO","company_id":<CID>,"mode":"RUN_MODE_DRY"}'          # cek warnings & total
   curl -sf -X POST "$API/api/v1/payroll/runs" -H "Authorization: Bearer $TOKEN_MAKER" \
     -d '{"yymm":202612,"division":"SOLO","company_id":<CID>,"process_date":"<YYYY-MM-DD>","mode":"RUN_MODE_COMMIT"}'
   curl -sf "$API/api/v1/payroll/runs?yymm=202612&division=SOLO" -H "Authorization: Bearer $TOKEN_MAKER"   # catat <RUN_ID>
   curl -sf -X POST "$API/api/v1/payroll/periods/202612/SOLO:approve" -H "Authorization: Bearer $TOKEN_CHECKER" -d '{}'
   ```
4. Laporan (Job `payroll-report`, `PAYROLL_APP_DSN` dari Job; keluaran ke `/out`, `kubectl cp` sebelum TTL 1 jam):
   ```sh
   ["recon-komponen","-yymm","202612","-division","SOLO","-company","<CID>","-out","/out/recon_komponen.xlsx"]
   ["reco","-yymm","202612","-division","SOLO","-company","<CID>","-out","/out/reco.xlsx"]
   ["bank","-yymm","202612","-division","SOLO","-company","<CID>","-transfer-date","<YYYY-MM-DD>","-out","/out/bank.xlsx"]
   ["gl","-yymm","202612","-division","SOLO","-company","<CID>","-out","/out/gl.xlsx"]
   ["slip","-yymm","202612","-division","SOLO","-company","<CID>","-out","/out/slip"]
   ```
   Periode belum APPROVED → ditolak; `-allow-open` hanya untuk gladi parsial (tercatat di audit).
   Bukti L.2: Σ bank = Σ net_pay run (dibaca dari workbook, agregat), workbook dibandingkan dengan versi manual HR.
5. Email uji (Job `payroll-mailer`; `-test-to` mengirim semua ke satu alamat uji, status item tidak berubah):
   ```sh
   ["create","-yymm","202612","-division","SOLO","-company","<CID>"]                       # catat batch=<BATCH>
   ["send","-batch","<BATCH>","-yymm","202612","-division","SOLO","-company","<CID>","-test-to","<alamat-uji>","-limit","3"]
   ["cancel","-batch","<BATCH>","-yymm","202612","-division","SOLO","-company","<CID>","-reason","gladi 202612 selesai"]
   ```
6. Ulangi 3–5 untuk JAKARTA. Simpan berkas keluaran di lokasi aman IT (data gaji nyata, tidak dikomit).

## 5. Go-live 202701 (production, T028j) dan rollback

1. Hari proses: absensi **riil** dari HRIS (D-58, D-61: ambil pada hari close legacy, sebelum periode dikunci), per divisi;
   `snapshot` menolak bila staging harian kosong (D-59 (1)):
   ```sh
   ["att","-dsn","$(PAYROLL_ETL_DSN)","-company","<CID>","-yymm","202701","-division","SOLO"]
   ["snapshot","-dsn","$(PAYROLL_ETL_DSN)","-company","<CID>","-yymm","202701","-division","SOLO"]
   ```
   Lalu `inputs` dari dump 202701 OPEN (pola 2.3: `inputs -dir /out/dump -dsn "$PAYROLL_ETL_DSN" -company <CID>`), run dry →
   commit oleh maker → approve oleh checker (pola 4.3, `yymm` 202701; `close` juga oleh bukan maker). Bagian 5.2 (recon) dikerjakan di DB salinan; tanpa dummy.
2. **Recon vs Oracle (syarat bayar D-62 (2b), D-68 (3))** di **DB salinan**, bukan production: `recon diff -target run:<RUN_ID>`
   butuh run LEGACY 202701 ACTIVE dan run ENGINE di DB yang sama, padahal satu periode hanya punya satu run ACTIVE dan
   `salary-legacy` menolak periode yang sudah dibuat engine. Alur: (a) `pg_dump` production → DB recon terpisah (mis.
   `payroll_recon`); (b) di salinan: `att` + `snapshot` + `inputs` 202701 (absensi **riil**, HRIS), run engine dry → commit
   (`<RUN_ID>`); (c) sesudah Oracle menghitung 202701: dump `salary-legacy` 202701 dimuat sebagai LEGACY di salinan;
   (d) `recon diff` di bawah, `PAYROLL_RECON_DSN` menunjuk salinan; (e) `DROP DATABASE` salinan sesudah keputusan bayar.
   Production tidak diubah oleh langkah ini. Perintahnya:
   ```sh
   ["diff","-yymm","202701","-division","SOLO","-company","<CID>","-target","run:<RUN_ID>","-out","/out/recon_202701_SOLO.json","-xlsx","/out/recon_202701_SOLO.xlsx"]
   ```
   (Job `payroll-recon`, `PAYROLL_RECON_DSN`; Job infra beralih di T033g3.) Kriteria: selisih 0 per komponen di luar D-47/D-50, Σ net_pay sama.
3. **Lulus** → laporan + email (pola 4.4–4.5 tanpa `-test-to`):
   ```sh
   ["send","-batch","<BATCH>","-yymm","202701","-division","SOLO","-company","<CID>","-wait"]
   ["report","-batch","<BATCH>","-yymm","202701","-division","SOLO","-company","<CID>","-out","/out/mail_report.xlsx"]
   ```
   Kirim ulang satu orang: `["resend","-batch","<BATCH>","-yymm","202701","-division","SOLO","-company","<CID>","-nik","<NIK>","-reason","<alasan>"]`.
4. **Rollback (gagal salah satu syarat D-62 (2))**: 202701 dibayar dari Oracle seperti biasa. Di GoApps: **jangan**
   jalankan `bank`, `slip`, atau `mailer send`; batch yang sudah dibuat di-`cancel` (pola 4.5). Periode GoApps 202701
   dibiarkan APPROVED/tidak dipakai bayar (reopen untuk run ulang bila perlu, D-68 tidak mengubah ini); hasil recon salinan menjadi bahan task selisih.
   Catat keputusan + tanggal di ACCEPTANCE L.4 (agregat, tanpa NIK), buat task selisih `T028jN`, go-live geser ke 202702
   (ulangi bagian 5 dengan `yymm` 202702).
