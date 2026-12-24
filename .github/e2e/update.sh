. .github/e2e/lib.sh
offer() { cp apks/$1.apk appdir/fjolka.apk; echo "{\"versionCode\":$1,\"versionName\":\"0.$1\"}" > appdir/fjolka.json; curl -s -b jar localhost:8090/api/app/android; echo; }
ver() { echo "installed: $(adb shell dumpsys package $P | grep -m1 -oE 'versionCode=[0-9]+')  pid: $(adb shell pidof $P)"; }
logs() { adb logcat -d -v time -s Update:V AndroidRuntime:E | grep -v "beginning of" | cut -c7-200; adb logcat -c; }
card() { ev "document.querySelector('main section.card')?.innerText.replace(/\n+/g,' | ')"; }
press() { ev "[...document.querySelectorAll('main section.card button')].find(b=>b.innerText.trim()==='$1')?.click();1"; }
top() { adb shell dumpsys activity activities | grep -m1 -E "topResumedActivity|mResumedActivity" | grep -oE "u[0-9]+ [^ ]+"; }
open() { adb shell am start -W -n $P/.ui.MainActivity >/dev/null; sleep ${1:-9}; }
settings() { ev "location.href='/settings/apps';1"; sleep 6; }
soon() { adb shell dumpsys jobscheduler | grep -E "JOB #.*$P" ; adb shell cmd jobscheduler run -f $P $1; sleep ${2:-20}; }
adb root; sleep 3; adb wait-for-device; adb reverse tcp:8090 tcp:8090
adb shell "settings put global hide_error_dialogs 1; svc power stayon true; input keyevent 224; wm dismiss-keyguard" || true
sleep 20; U=0; SDK=$(adb shell getprop ro.build.version.sdk | tr -d '\r'); echo "SDK $SDK"
adb install -r apks/100.apk; adb shell cmd locale set-app-locales $P --user 0 --locales de-DE || true; adb shell input keyevent 3; sleep 4
setup
say "no app on the server"; settings; card; logs
say "server has 200, not allowed yet"; offer 200; ev "fjolkaNative.postMessage(JSON.stringify({type:'update',action:'check'}));1"; sleep 8; ev "fetch('/api/app/android').then(r=>r.status)"; sleep 6; card; shot 01-not-allowed; logs
press "Updates erlauben"; sleep 4; top; shot 02-allow
adb shell appops set $P REQUEST_INSTALL_PACKAGES allow; sleep 2; adb shell input keyevent 4; sleep 3; open; settings; card; shot 03-ready
say "a song to go on with"; ev "location.href='/albums/3';1"; sleep 6
ev "[...document.querySelectorAll('main button')].find(b=>/^Alle abspielen/.test((b.innerText.trim()||b.ariaLabel||'')))?.click();1"; sleep 12; sess
say "music plays: must not install"; adb shell input keyevent 3; sleep 2; logs; soon 2; ver; logs
say "paused just now: must not install"; adb shell cmd media_session dispatch pause; sleep 3; soon 2 6; ver; logs; sess
say "quiet for 3 minutes: installs by itself (Android 12+)"; sleep 185; soon 2 30; ver; logs; top; adb shell dumpsys jobscheduler | grep -E "JOB #.*$P"
say "opened again: signed in, same song and place"; open 6; top; shot 04-after-open
settings; card; sess; shot 05-current; logs
say "300: installed by hand while music plays"; offer 300; adb shell cmd media_session dispatch play; sleep 4; press "Nach Update suchen"; sleep 8; card; press "Jetzt installieren"; sleep 5; top; shot 06-by-hand
sleep 20; ver; logs; open; settings; card
say "350: Android asks (low target SDK); nobody is there, so at the next opening"; offer 350; press "Nach Update suchen"; sleep 8; card; adb shell cmd media_session dispatch pause; adb shell input keyevent 3; sleep 190; logs; soon 2 15; ver; logs; top
open 8; top; shot 06b-asks; adb shell rm -f /sdcard/u.xml; adb shell uiautomator dump /sdcard/u.xml >/dev/null; adb pull /sdcard/u.xml u.xml >/dev/null; grep -oE 'text="[^"]+"' u.xml | head
tapb() { read -r x y < <(python3 -c "
import re,sys;s=open('u.xml').read();m=re.search(r'resource-id=\"android:id/button$1\"[^>]*bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]',s);a=list(map(int,m.groups()));print((a[0]+a[2])//2,(a[1]+a[3])//2)"); adb shell input tap $x $y; }
say "declined: not again today"; tapb 2; sleep 5; ver; logs; adb shell input keyevent 3; open 8; top; logs
say "by hand: asks, accepted"; settings; card; press "Jetzt installieren"; sleep 8; top; tapb 1; sleep 20; ver; logs; open; settings; card
say "400 has a foreign key: refused, the app stays"; offer 400; press "Nach Update suchen"; sleep 8; press "Jetzt installieren"; sleep 5; sleep 15; ver; card; shot 07-refused; logs
say crashes; adb logcat -d -b crash | tail -20
emit
