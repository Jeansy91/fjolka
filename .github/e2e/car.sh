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
media; sleep 6; page 10-start
say entdecken; tapt Entdecken; page 12-entdecken
say playlists; tapt Playlists; page 14-playlists
say alben; tapt Alben; page 16-alben
say artist; tapt "2 Alben"; shot 17-artist; dump; texts; back; dump; texts
tapt Playlists; tapt "Abends auf der Autobahn"; shot 18-liste; dump; texts
say "song from the list"; tapt "Glass Harbor"; sess; shot 20-laeuft; adb shell input tap 887 471; sleep 3; shot 21-mehr; dump; texts
media; dump; texts; back; dump; texts
say "mix"; media; tapt Start; tapt "Entdeckermix"; sess; shot 22-mix
media; back; dump; texts
say search; tapt "Suchen" || tapt "Suche" || tapt "Search"; dump; texts; grep -oE 'resource-id="[^"]*search[^"]*"' u.xml | sort -u; adb shell input text nordlys; sleep 6; adb shell input keyevent 66; sleep 5; shot 30-suche; dump; texts; down; shot 31-suche; dump; texts
adb logcat -d -b crash | grep -A25 jeansy | head -50
emit
