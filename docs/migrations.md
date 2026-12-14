# Database Migrations

Satu-satunya panduan cara membuat migration di goapps-backend. Tool: **golang-migrate v4**. Aturan database per service: [ADR 0001](adr/0001-one-database-per-service.md).

## TL;DR

```bash
cd services/<finance|iam|ppc>                   # WAJIB dari folder service, bukan root backend
make migrate-create NAME=create_mst_item        # snake_case, huruf kecil, tanpa spasi
# → migrations/postgres/20261210074500_create_mst_item.up.sql
# → migrations/postgres/20261210074500_create_mst_item.down.sql
# isi kedua file, lalu sebelum push (dari root backend):
git fetch upstream && make migration-lint BASE=upstream/main
```

## Di mana menjalankannya?

| Pertanyaan | Jawaban |
|---|---|
| Dari mana `make migrate-create`? | Dari folder service: `services/finance`, `services/iam`, atau `services/ppc`. Root backend **tidak** punya target `migrate-create`. |
| File dibuat di mana? | Otomatis di `services/<svc>/migrations/postgres/` milik service tempat kamu menjalankan perintah. Jangan pindah ke service lain. |
| Migration untuk menu/permission service lain? | Menu, permission, dan role selalu di-seed oleh **IAM**, jadi buat di `services/iam`. Tidak boleh ada SQL lintas service. |
| Service baru? | Buat `services/<svc>/migrations/postgres/`, lalu salin target `migrate-create` dari Makefile service lain. |

## Penamaan

Format file: `<versi>_<nama>.up.sql` dan `<versi>_<nama>.down.sql`.

- **Versi** = timestamp UTC `YYYYMMDDHHMMSS` yang dibuat otomatis oleh `make migrate-create`. Jangan ditulis manual dan jangan copy dari file lain.
- **Nama** = `snake_case`: huruf kecil `a-z`, angka, dan underscore. Tanpa spasi, tanpa `-`, tanpa huruf besar. Makefile dan CI (lint R0) menolak nama di luar format ini.
- Polanya mirip Laravel (`create_users_table`), tapi versinya tanpa underscore pemisah (`20261210074500_`, bukan `2026_12_10_074500_`).
- Awali dengan kata kerja, lalu objeknya:

| Tujuan | Contoh `NAME=` |
|---|---|
| Tabel baru | `create_mst_item` |
| Tambah kolom | `add_is_active_to_mst_item` |
| Ubah/hapus kolom | `alter_mst_item_price_numeric`, `drop_legacy_code_from_mst_item` |
| Index | `add_idx_mst_item_code` |
| Seed data / permission / menu | `seed_item_permissions`, `seed_menu_item` |
| Perbaikan data | `fix_mst_item_null_uom` |

File lama `000001_...` sampai `000630_...` **tetap seperti apa adanya**. Jangan di-rename. Timestamp selalu lebih besar dari nomor lama, jadi urutannya tetap benar.

## Isi file

- Selalu buat pasangan `up` dan `down`. `down` harus membatalkan `up` dengan tepat.
- Buat idempotent: `IF NOT EXISTS` / `IF EXISTS`, `ON CONFLICT DO NOTHING` untuk seed.
- Hanya schema `public`. Dilarang `CREATE SCHEMA`, `SET search_path`, `OWNER TO`, `GRANT`/`REVOKE`, `dblink`/FDW, atau referensi ke schema/DB lain. Semua ini dicek otomatis oleh lint R1–R6.
- Migration yang **sudah di-merge tidak boleh diedit atau di-rename**. Kalau perlu perubahan, buat migration baru.
- Satu migration untuk satu perubahan logis. Perubahan data besar sebaiknya dipisah dari perubahan struktur.

## Kenapa timestamp, dan kenapa ada rule R8?

Dulu nomornya berurutan (`000631`, `000632`, …), sehingga dua dev yang bekerja paralel sering memakai nomor yang sama. Timestamp menyelesaikan bentrok nama, **tapi tidak cukup sendirian**:

> golang-migrate **tidak** seperti Laravel. Laravel mencatat setiap migration yang sudah jalan, sedangkan golang-migrate hanya menyimpan **satu angka versi tertinggi** di `schema_migrations_<svc>`. File dengan versi **lebih kecil** dari versi yang sudah ter-apply akan **dilewati diam-diam**: tidak ada error, tapi tabel/kolomnya tidak pernah dibuat di staging/prod.

Contoh: A membuat migration jam 09:00 dan B jam 10:00. PR B di-merge dan di-deploy lebih dulu, sehingga DB sudah di versi 10:00. Saat PR A masuk, file 09:00 tidak pernah dijalankan.

**R8** mencegah ini. Di CI, setiap migration baru di PR harus:
1. berupa timestamp 14 digit, dan
2. **lebih baru** dari semua migration service itu yang sudah ada di branch tujuan (`main`).

R8 juga berjalan saat push ke `main`, untuk menangkap PR yang di-merge dengan check yang sudah basi.

**Pengecualian: service baru.** Kalau service itu belum punya migration sama sekali di `main` (PR pertama sebuah service baru), R8 tidak dicek untuk service tersebut. Belum ada DB yang menjalankan versinya, jadi tidak ada versi yang bisa terlewati, dan nomor urut `000001_...` boleh dipakai. Begitu PR pertama itu masuk `main`, semua migration berikutnya untuk service itu wajib memakai timestamp yang lebih baru, seperti service lain.

## Kalau R8 gagal (ada migration lebih baru yang masuk duluan)

Lakukan ini hanya untuk migration yang **belum di-merge**:

```bash
git fetch upstream && git rebase upstream/main
cd services/<svc>
make migrate-create NAME=<nama_yang_sama>      # dapat timestamp baru
# pindahkan isi SQL lama ke file baru, lalu hapus pasangan lama:
git rm migrations/postgres/<timestamp_lama>_<nama>.up.sql migrations/postgres/<timestamp_lama>_<nama>.down.sql
cd ../.. && make migration-lint BASE=upstream/main
```

Kalau ada test yang membaca file migration lewat nama (`os.ReadFile("2026..._x.up.sql")`), update juga namanya.

## Menjalankan migration lokal

```bash
cd services/<svc>
make migrate-up        # apply semua yang pending
make migrate-down      # rollback 1 migration terakhir
# DB v2 (seperti VPS), dari root backend:
make v2-migrate
```

Di staging/prod, migration dijalankan oleh setup/migrate job di goapps-infra (`migrate up` dengan role `<svc>_owner`, table `schema_migrations_<svc>`), bukan manual.

## Checklist PR yang membawa migration

- [ ] Dibuat lewat `make migrate-create` dari folder service yang benar
- [ ] Nama `snake_case`, ada `up` dan `down`, idempotent
- [ ] `make migration-lint BASE=upstream/main` hijau
- [ ] `make migrate-up` lalu `make migrate-down` lalu `make migrate-up` berhasil di DB lokal
- [ ] Tidak mengedit atau me-rename migration yang sudah di-merge
