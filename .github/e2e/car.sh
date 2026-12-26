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
down() { adb shell input swipe 512 440 512 ${1:-170} 900; sleep 4; }
page() { shot $1-a; dump; texts; down; shot $1-b; dump; texts; down; shot $1-c; dump; texts; down; shot $1-d; dump; texts; }
back() { adb shell input keyevent 4; sleep 5; }
until_() { local i; for i in 1 2 3 4 5 6 7 8; do dump; grep -q "text=\"$1\"" u.xml && return; down 260; done; echo "NOT FOUND: $1"; texts; }
until_() { local i; for i in 1 2 3 4 5 6 7 8; do dump; grep -q "text=\"$1\"" u.xml && return; down 260; done; echo "NOT FOUND: $1"; texts; }
again() { adb shell cmd media_session dispatch pause; adb shell am force-stop com.android.car.media; media; }
media; sleep 6
say entdecken; tapt Entdecken; until_ "Deine Top-Künstler"; down; shot 13-entdecken; dump; texts
say alben; tapt Alben; until_ "Nach Künstler"; down; shot 16-alben; dump; texts; until_ "2 Alben"; tapt "2 Alben"; shot 17-artist; dump; texts
again; say search; adb shell input tap 815 123; sleep 5; adb shell input text nordlys; sleep 6; adb shell input keyevent 66; sleep 5; shot 31-suche; dump; texts; down; shot 32-suche; dump; texts; down; shot 32b-suche; dump; texts
again; say mix; tapt Start; until_ "Tagesmix 1"; tapt "Tagesmix 1"; sess; shot 33-mix; adb shell input tap 973 595; sleep 2; shot 34-mehr; adb shell input tap 973 595; sleep 2; adb shell input tap 908 124; sleep 3; shot 35-schlange; dump; texts
again; tapt Start; shot 40-start; down 250; shot 41-start; dump; texts
say resume; again; tapt Start; tapt Weiterhören; sess; shot 42-weiter
adb logcat -d -b crash | grep -A25 jeansy | head -50
emit
