. .github/e2e/lib.sh
prep
setup; shot 03-home
dump() { local i; for i in 1 2 3 4 5; do adb shell rm -f /sdcard/u.xml; adb shell uiautomator dump /sdcard/u.xml >/dev/null 2>&1; adb pull /sdcard/u.xml u.xml >/dev/null 2>&1 && return; sleep 2; done; echo "DUMP FAILED"; }
texts() { python3 -c "
import re;print('  texts:',[t for t in re.findall(r'text=\"([^\"]+)\"',open('u.xml').read())])"; }
tapt() { dump; r=$(python3 - "$1" <<'P'
import re,sys
for n in re.findall(r'<node[^>]*>',open('u.xml').read()):
    if 'text="%s"'%sys.argv[1] in n:
        a=list(map(int,re.search(r'bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]',n).groups()));print((a[0]+a[2])//2,(a[1]+a[3])//2);break
P
); [ -n "$r" ] || { echo "TAP FAILED: $1"; texts; return 1; }; adb shell input tap $r; echo "tapped $1"; sleep 7; }
media() { adb shell cmd media_session dispatch pause; sleep 2; adb shell am start --user $U -a android.car.intent.action.MEDIA_TEMPLATE -e android.car.intent.extra.MEDIA_COMPONENT $P/$P.service.PlaybackService >/dev/null; sleep 6; }
media; sleep 6; shot 10-start; dump; texts
say "one tap plays from Start"; tapt "$(python3 -c "
import re;t=re.findall(r'text=\"([^\"]+)\"[^>]*resource-id=\"com.android.car.media:id/title\"',open('u.xml').read());print([x for x in t if x!='Zuletzt gehört'][0])")"; sess; shot 11-start-playing
media; adb shell input keyevent 4; sleep 2; media
say playlists; tapt Playlists; shot 12-playlists; dump; texts
tapt "Abends auf der Autobahn"; shot 13-playlist; dump; texts
say "play row"; tapt Abspielen; sess; shot 14-playing; adb shell input tap 887 471; sleep 2; shot 14b-more; adb shell input tap 887 471; sleep 2
say "next"; adb shell cmd media_session dispatch next; sleep 6; sess; plays
media; dump; texts; shot 15-after
grep -q 'text="Radios"' u.xml || { adb shell input keyevent 4; sleep 3; dump; texts; }
grep -q 'text="Radios"' u.xml || { adb shell input keyevent 4; sleep 3; dump; texts; }
tapt Radios; shot 16-radios; tapt Alben; shot 17-alben; dump; texts
tapt Start; shot 18-start; dump; texts
adb logcat -d -b crash | grep -A25 jeansy | head -50
emit
