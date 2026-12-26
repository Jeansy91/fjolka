. .github/e2e/lib.sh
prep
setup
dump() { local i; for i in 1 2 3 4 5; do adb shell rm -f /sdcard/u.xml; adb shell uiautomator dump /sdcard/u.xml >/dev/null 2>&1; adb pull /sdcard/u.xml u.xml >/dev/null 2>&1 && return; sleep 2; done; echo "DUMP FAILED"; }
texts() { python3 -c "
import re;print('  texts:',[t for t in re.findall(r'text=\"([^\"]+)\"',open('u.xml').read())])"; }
tapt() { dump; r=$(python3 - "$1" <<'P'
import re,sys
for n in re.findall(r'<node[^>]*>',open('u.xml').read()):
    if 'text="%s"'%sys.argv[1] in n or 'content-desc="%s"'%sys.argv[1] in n:
        a=list(map(int,re.search(r'bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]',n).groups()));print((a[0]+a[2])//2,(a[1]+a[3])//2);break
P
); [ -n "$r" ] || { echo "TAP FAILED: $1"; texts; return 1; }; adb shell input tap $r; echo "tapped $1"; sleep 7; }
media() { adb shell cmd media_session dispatch pause; sleep 2; adb shell am start --user $U -a android.car.intent.action.MEDIA_TEMPLATE -e android.car.intent.extra.MEDIA_COMPONENT $P/$P.service.PlaybackService >/dev/null; sleep 6; }
down() { adb shell input swipe 512 600 512 ${1:-250} 900; sleep 4; }
page() { shot $1-a; dump; texts; down; shot $1-b; dump; texts; down; shot $1-c; dump; texts; down; shot $1-d; dump; texts; }
back() { adb shell input keyevent 4; sleep 5; }
until_() { local i; for i in 1 2 3 4 5 6 7 8; do dump; grep -q "text=\"$1\"" u.xml && return; down 380; done; echo "NOT FOUND: $1"; texts; }
media; sleep 6
say "song from a list"; tapt Playlists; tapt "Abends auf der Autobahn"; shot 18-liste; dump; texts
tapt "Glass Harbor" || tapt "Lanterns" || tapt "Slow Signal"; sess; shot 20-laeuft; adb shell input tap 887 471; sleep 3; shot 21-mehr; dump; texts
media; dump; texts; shot 22-danach; back; dump; texts
for i in 1 2; do grep -q 'text="Alben"' u.xml || { back; dump; texts; }; done
adb shell am force-stop com.android.car.media; media; dump; texts
tapt Start; shot 10-start; dump; texts; down; shot 11-start; dump; texts
say entdecken; tapt Entdecken; shot 12-entdecken; dump; texts; until_ "Deine Top-Künstler"; down 400; shot 13-entdecken; dump; texts
say alben; tapt Alben; until_ "Nach Künstler"; down 300; shot 16-alben; dump; texts; until_ "2 Alben"; tapt "2 Alben"; shot 17-artist; dump; texts
adb shell am force-stop com.android.car.media; media
say search; adb shell input tap 815 123; sleep 5; shot 29-suche; dump; texts; adb shell input text nordlys; sleep 6; shot 30-suche; adb shell input keyevent 66; sleep 5; shot 31-suche; dump; texts; down; shot 32-suche; dump; texts
adb shell am force-stop com.android.car.media; media
say mix; tapt Start; until_ "Tagesmix 1"; tapt "Tagesmix 1"; sess; shot 33-mix
adb logcat -d -b crash | grep -A25 jeansy | head -50
emit
