#!/usr/bin/env bash
# Skrip UAT backend SIRAM (issue #14): menjalankan alur nyata terhadap server
# lokal dengan DB dummy yang sudah di-seed (`go run ./cmd/seed` / `make seed`).
#
# Pemakaian:
#   BASE_URL=http://localhost:8080 bash scripts/uat.sh
#
# Prasyarat: curl, python3, server lokal berjalan (APP_ENV=development) dan
# DATABASE_URL menunjuk database dummy berisi data demo hasil seeder.
# JANGAN jalankan terhadap database produksi.
set -u

BASE_URL="${BASE_URL:-http://localhost:8080}"
ORIGIN="${ORIGIN:-http://localhost:5173}"
ADMIN_EMAIL="${ADMIN_EMAIL:-demo.barber@siram.demo}"
ADMIN_PASSWORD="${ADMIN_PASSWORD:-DemoSIRAM123}"
SLUG="${SLUG:-demo-barber-cianjur}"

WORK_DIR="$(mktemp -d)"
COOKIE_JAR="$WORK_DIR/cookies.txt"
RESP="$WORK_DIR/resp.json"
trap 'rm -rf "$WORK_DIR"' EXIT

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf 'PASS  %s\n' "$1"; }
fail() { FAIL=$((FAIL + 1)); printf 'FAIL  %s: %s\n' "$1" "${2:-}"; }
check() { # check <nama> <aktual> <harapan>
	if [ "$2" = "$3" ]; then pass "$1"; else fail "$1" "dapat [$2], harap [$3]"; fi
}

# py '<ekspresi python atas variabel d>' membaca JSON response dari stdin.
py() {
	python3 -c 'import json,sys
d=json.load(sys.stdin)
'"$1"
}

# winpath mengubah path MSYS (/tmp/...) menjadi path Windows untuk program
# native (curl.exe di Git Bash Windows tidak mengenal /tmp).
winpath() {
	if command -v cygpath >/dev/null 2>&1; then
		cygpath -w "$1"
	else
		printf '%s' "$1"
	fi
}
COOKIE_JAR_WIN="$(winpath "$COOKIE_JAR")"

# req <METHOD> <PATH> [BODY] [argumen curl tambahan...] -> mencetak HTTP code,
# body tersimpan di $RESP. Body diambil lewat stdout (bukan -o file) agar
# bekerja sama di Linux maupun Git Bash Windows.
req() {
	local method="$1" path="$2" body="${3:-}"
	shift 3 2>/dev/null || shift $#
	local args=(-sS -w $'\n%{http_code}' -X "$method" "$BASE_URL$path" -H 'Accept: application/json')
	if [ -n "$body" ]; then
		args+=(-H 'Content-Type: application/json' --data "$body")
	fi
	local raw
	raw=$(curl "${args[@]}" "$@" 2>"$WORK_DIR/curl.err") || {
		cat "$WORK_DIR/curl.err" >&2
		printf '' >"$RESP"
		echo 000
		return
	}
	local code="${raw##*$'\n'}"
	local resp_body="${raw%$'\n'*}"
	printf '%s' "$resp_body" >"$RESP"
	printf '%s' "$code"
}

echo "== UAT SIRAM backend =="
echo "BASE_URL=$BASE_URL SLUG=$SLUG ADMIN=$ADMIN_EMAIL"
echo

# --- 1. Health check -------------------------------------------------------
code=$(req GET /healthz "")
check "healthz 200" "$code" "200"
check "healthz status ok" "$(py 'print(d.get("status"))' <"$RESP")" "ok"
check "healthz database up" "$(py 'print(d.get("database"))' <"$RESP")" "up"

# --- 2. Profil usaha publik ------------------------------------------------
code=$(req GET "/api/v1/businesses/$SLUG" "")
check "GET profil publik 200" "$code" "200"
check "profil publik success" "$(py 'print(d.get("success"))' <"$RESP")" "True"
SERVICE_ID=$(py 'print(d["data"]["services"][0]["id"])' <"$RESP")
SERVICE_NAME=$(py 'print(d["data"]["services"][0]["nama_layanan"])' <"$RESP")
HOLIDAYS_JSON=$(py 'print(json.dumps(d["data"]["business"]["tanggal_libur_khusus"]))' <"$RESP")
if [ -n "$SERVICE_ID" ] && [ "$SERVICE_ID" != "None" ]; then
	pass "profil publik memuat layanan aktif ($SERVICE_NAME)"
else
	fail "profil publik memuat layanan aktif" "service_id kosong"
fi

# Pilih tanggal uji >= hari ini+2 WIB yang bukan Senin (libur rutin) dan
# bukan tanggal libur khusus usaha.
DATE=$(python3 - "$HOLIDAYS_JSON" <<'PY'
import datetime, json, sys
holidays = set(json.loads(sys.argv[1]))
wib = datetime.timezone(datetime.timedelta(hours=7))
day = datetime.datetime.now(wib).date() + datetime.timedelta(days=2)
while day.weekday() == 0 or day.isoformat() in holidays:
    day += datetime.timedelta(days=1)
print(day.isoformat())
PY
)
echo "tanggal uji: $DATE (layanan $SERVICE_NAME)"

# --- 3. Daftar slot kosong -------------------------------------------------
code=$(req GET "/api/v1/businesses/$SLUG/slots?service_id=$SERVICE_ID&date=$DATE" "")
check "GET slots 200" "$code" "200"
check "slots bukan hari libur" "$(py 'print(d["data"]["is_holiday"])' <"$RESP")" "False"
SLOT1=$(py 'print(d["data"]["slots"][0]["jam_mulai"] if d["data"]["slots"] else "")' <"$RESP")
if [ -n "$SLOT1" ]; then
	pass "slots berisi minimal satu jam ($SLOT1)"
else
	fail "slots berisi minimal satu jam" "daftar slot kosong"
fi

# --- 4. Booking online publik ----------------------------------------------
WA="0812$(python3 -c 'import time; print("%08d" % (int(time.time()) % 100000000))')"
BOOKING_BODY=$(python3 - "$SLUG" "$SERVICE_ID" "$DATE" "$SLOT1" "$WA" <<'PY'
import json, sys
slug, sid, date, jam, wa = sys.argv[1:6]
print(json.dumps({
    "business_slug": slug, "service_id": sid, "tanggal": date, "jam_mulai": jam,
    "nama_pelanggan": "UAT Pelanggan", "no_wa": wa,
}))
PY
)
code=$(req POST /api/v1/bookings "$BOOKING_BODY")
check "POST booking online 201" "$code" "201"
KODE=$(py 'print(d["data"]["kode_booking"])' <"$RESP")
MASKED=$(py 'print(d["data"]["no_wa_masked"])' <"$RESP")
check "booking no_wa_masked terformat" "$(python3 -c 'import re,sys; print(bool(re.fullmatch(r"0812-\*\*\*\*-\d{4}", sys.argv[1])))' "$MASKED")" "True"
if grep -q "$WA" "$RESP" || grep -q '62812' "$RESP"; then
	fail "response booking tidak memuat WA penuh" "nomor WA bocor di response"
else
	pass "response booking tidak memuat WA penuh (masked $MASKED)"
fi
echo "kode booking: $KODE"

# --- 5. Tiket publik (status + WA masked) ----------------------------------
code=$(req GET "/api/v1/bookings/$KODE" "")
check "GET tiket publik 200" "$code" "200"
check "tiket status menunggu" "$(py 'print(d["data"]["status"])' <"$RESP")" "menunggu"
check "tiket no_wa_masked sama" "$(py 'print(d["data"]["no_wa_masked"])' <"$RESP")" "$MASKED"
if grep -q "$WA" "$RESP" || grep -q '62812' "$RESP"; then
	fail "tiket publik tidak memuat WA penuh" "nomor WA bocor di tiket"
else
	pass "tiket publik tidak memuat WA penuh"
fi

# --- 6. Slot hilang setelah booking ----------------------------------------
code=$(req GET "/api/v1/businesses/$SLUG/slots?service_id=$SERVICE_ID&date=$DATE" "")
check "slot $SLOT1 hilang setelah booking" "$(SLOT1="$SLOT1" py 'print(any(s["jam_mulai"] == __import__("os").environ["SLOT1"] for s in d["data"]["slots"]))' <"$RESP")" "False"

# --- 7. Login admin (cookie jar) -------------------------------------------
code=$(req POST /api/v1/auth/login "{\"email\":\"$ADMIN_EMAIL\",\"password\":\"$ADMIN_PASSWORD\"}" -c "$COOKIE_JAR_WIN")
check "POST login admin 200" "$code" "200"
if grep -q 'admin_session' "$COOKIE_JAR"; then
	pass "cookie admin_session tersimpan di cookie jar"
else
	fail "cookie admin_session tersimpan di cookie jar" "cookie tidak ditemukan"
fi

# --- 8. Antrean admin ------------------------------------------------------
code=$(req GET "/api/v1/admin/bookings?date=$DATE" "" -b "$COOKIE_JAR_WIN")
check "GET antrean admin 200" "$code" "200"
BOOKING_ID=$(KODE="$KODE" py 'print(next((b["id"] for b in d["data"]["bookings"] if b["kode_booking"] == __import__("os").environ["KODE"]), ""))' <"$RESP")
if [ -n "$BOOKING_ID" ]; then
	pass "booking $KODE tampil di antrean admin"
else
	fail "booking tampil di antrean admin" "tidak ditemukan"
fi

# --- 9. PATCH status booking ----------------------------------------------
code=$(req PATCH "/api/v1/admin/bookings/$BOOKING_ID/status" '{"status":"sedang_dilayani"}' -b "$COOKIE_JAR_WIN" -H "Origin: $ORIGIN")
check "PATCH status -> sedang_dilayani 200" "$code" "200"
check "status booking menjadi sedang_dilayani" "$(py 'print(d["data"]["status"])' <"$RESP")" "sedang_dilayani"
code=$(req PATCH "/api/v1/admin/bookings/$BOOKING_ID/status" '{"status":"batal"}' -b "$COOKIE_JAR_WIN" -H "Origin: $ORIGIN")
check "PATCH status -> batal 200" "$code" "200"
check "status booking menjadi batal" "$(py 'print(d["data"]["status"])' <"$RESP")" "batal"

# --- 10. Cancel mengembalikan slot ----------------------------------------
code=$(req GET "/api/v1/businesses/$SLUG/slots?service_id=$SERVICE_ID&date=$DATE" "")
check "slot $SLOT1 kembali setelah batal" "$(SLOT1="$SLOT1" py 'print(any(s["jam_mulai"] == __import__("os").environ["SLOT1"] for s in d["data"]["slots"]))' <"$RESP")" "True"

# --- 11. Walk-in tanpa WA --------------------------------------------------
WALKIN_BODY=$(python3 - "$SERVICE_ID" "$DATE" "$SLOT1" <<'PY'
import json, sys
sid, date, jam = sys.argv[1:4]
print(json.dumps({"service_id": sid, "tanggal": date, "jam_mulai": jam, "nama_pelanggan": "UAT Walk In"}))
PY
)
code=$(req POST /api/v1/admin/bookings/walk-in "$WALKIN_BODY" -b "$COOKIE_JAR_WIN" -H "Origin: $ORIGIN")
check "POST walk-in tanpa WA 201" "$code" "201"
check "walk-in no_wa null" "$(py 'print(d["data"]["no_wa"] is None)' <"$RESP")" "True"
check "walk-in sumber walk_in" "$(py 'print(d["data"]["sumber"])' <"$RESP")" "walk_in"
WALKIN_ID=$(py 'print(d["data"]["id"])' <"$RESP")
code=$(req GET "/api/v1/businesses/$SLUG/slots?service_id=$SERVICE_ID&date=$DATE" "")
check "slot $SLOT1 hilang setelah walk-in" "$(SLOT1="$SLOT1" py 'print(any(s["jam_mulai"] == __import__("os").environ["SLOT1"] for s in d["data"]["slots"]))' <"$RESP")" "False"
code=$(req PATCH "/api/v1/admin/bookings/$WALKIN_ID/status" '{"status":"batal"}' -b "$COOKIE_JAR_WIN" -H "Origin: $ORIGIN")
check "walk-in dibatalkan untuk membersihkan data uji" "$code" "200"

# --- 12. Tambah tanggal libur khusus -> publik & slot berubah -------------
DATE2=$(python3 - "$DATE" "$HOLIDAYS_JSON" <<'PY'
import datetime, json, sys
start = datetime.date.fromisoformat(sys.argv[1])
holidays = set(json.loads(sys.argv[2]))
day = start + datetime.timedelta(days=1)
while day.weekday() == 0 or day.isoformat() in holidays:
    day += datetime.timedelta(days=1)
print(day.isoformat())
PY
)
code=$(req GET /api/v1/admin/business "" -b "$COOKIE_JAR_WIN")
check "GET admin business 200" "$code" "200"
cp "$RESP" "$WORK_DIR/business_before.json"
BUSINESS_BEFORE="$(winpath "$WORK_DIR/business_before.json")"
PUT_BODY=$(python3 - "$BUSINESS_BEFORE" "$DATE2" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))["data"]["business"]
allowed = ["nama_usaha", "deskripsi", "alamat", "link_gmaps", "no_wa", "jam_buka", "jam_tutup",
           "jam_istirahat_mulai", "jam_istirahat_selesai", "hari_libur_rutin",
           "tanggal_libur_khusus", "enable_staff_selection"]
body = {key: data.get(key) for key in allowed}
body["tanggal_libur_khusus"] = sorted(set(data.get("tanggal_libur_khusus") or []) | {sys.argv[2]})
print(json.dumps(body))
PY
)
code=$(req PUT /api/v1/admin/business "$PUT_BODY" -b "$COOKIE_JAR_WIN" -H "Origin: $ORIGIN")
check "PUT tambah tanggal libur khusus $DATE2 200" "$code" "200"
code=$(req GET "/api/v1/businesses/$SLUG" "")
check "profil publik memuat tanggal libur $DATE2" "$(DATE2="$DATE2" py 'print(__import__("os").environ["DATE2"] in d["data"]["business"]["tanggal_libur_khusus"])' <"$RESP")" "True"
code=$(req GET "/api/v1/businesses/$SLUG/slots?service_id=$SERVICE_ID&date=$DATE2" "")
check "slots $DATE2 menjadi hari libur" "$(py 'print(d["data"]["is_holiday"])' <"$RESP")" "True"
check "slots hari libur kosong" "$(py 'print(len(d["data"]["slots"]))' <"$RESP")" "0"
# Kembalikan daftar libur semula.
RESTORE_BODY=$(python3 - "$BUSINESS_BEFORE" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))["data"]["business"]
allowed = ["nama_usaha", "deskripsi", "alamat", "link_gmaps", "no_wa", "jam_buka", "jam_tutup",
           "jam_istirahat_mulai", "jam_istirahat_selesai", "hari_libur_rutin",
           "tanggal_libur_khusus", "enable_staff_selection"]
print(json.dumps({key: data.get(key) for key in allowed}))
PY
)
code=$(req PUT /api/v1/admin/business "$RESTORE_BODY" -b "$COOKIE_JAR_WIN" -H "Origin: $ORIGIN")
check "PUT kembalikan daftar libur semula 200" "$code" "200"

# --- 13. Nonaktifkan layanan -> profil publik berubah ---------------------
code=$(req PATCH "/api/v1/admin/services/$SERVICE_ID/toggle" "" -b "$COOKIE_JAR_WIN" -H "Origin: $ORIGIN")
check "PATCH toggle layanan 200" "$code" "200"
check "layanan menjadi nonaktif" "$(py 'print(d["data"]["service"]["is_active"])' <"$RESP")" "False"
code=$(req GET "/api/v1/businesses/$SLUG" "")
check "layanan nonaktif hilang dari profil publik" "$(SERVICE_ID="$SERVICE_ID" py 'print(any(s["id"] == __import__("os").environ["SERVICE_ID"] for s in d["data"]["services"]))' <"$RESP")" "False"
code=$(req PATCH "/api/v1/admin/services/$SERVICE_ID/toggle" "" -b "$COOKIE_JAR_WIN" -H "Origin: $ORIGIN")
check "PATCH toggle layanan kembali 200" "$code" "200"
check "layanan aktif kembali" "$(py 'print(d["data"]["service"]["is_active"])' <"$RESP")" "True"
code=$(req GET "/api/v1/businesses/$SLUG" "")
check "layanan aktif tampil lagi di profil publik" "$(SERVICE_ID="$SERVICE_ID" py 'print(any(s["id"] == __import__("os").environ["SERVICE_ID"] for s in d["data"]["services"]))' <"$RESP")" "True"

# --- 14. Akses admin tanpa cookie -> 401 -----------------------------------
code=$(req GET /api/v1/admin/business "")
check "GET admin tanpa cookie 401" "$code" "401"
check "error code UNAUTHORIZED" "$(py 'print(d["error"]["code"])' <"$RESP")" "UNAUTHORIZED"

echo
echo "UAT SIRAM: $PASS lulus, $FAIL gagal"
[ "$FAIL" -eq 0 ]
