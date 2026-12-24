. .github/e2e/lib.sh
prep; setup; shot 03-home
say "play album from the page"
ev "location.href='/albums/3';1"; sleep 6; shot 04-album
ev "[...document.querySelectorAll('main button')].slice(0,30).map(b=>b.innerText.trim()||b.ariaLabel||b.title)"
ev "[...document.querySelectorAll('main button')].find(b=>/^Alle abspielen/.test((b.innerText.trim()||b.ariaLabel||'')))?.click();1"; sleep 9
sess; ev "document.querySelector('footer').innerText"; shot 05-playing
ev "document.querySelectorAll('audio').length"
say "next from the page"; ev "[...document.querySelectorAll('footer button')].map(b=>b.ariaLabel||b.title||b.innerText.trim())"
ev "[...document.querySelectorAll('footer button')].find(b=>/(Weiter|chst)/.test(b.ariaLabel||b.title||b.innerText))?.click();1"; sleep 5; sess; plays
say "notification next, page mirrors"; adb shell cmd media_session dispatch next; sleep 5; sess; ev "document.querySelector('footer').innerText"; plays
say "home, screen off, natural advance"; adb shell input keyevent 3; sleep 2; adb shell cmd statusbar expand-notifications; sleep 3; shot 06-notification; adb shell cmd statusbar collapse
adb shell input keyevent 223; sleep 20; sess; adb shell input keyevent 224; sleep 2; shot 07-lockscreen; adb shell wm dismiss-keyguard; sleep 2
say "swipe away"; T=$(adb shell dumpsys activity recents | grep -oE "Task\{[^ ]+ #[0-9]+[^}]*fjolka" | head -1 | grep -oE '#[0-9]+' | tr -d '#'); echo task $T; adb shell am stack remove $T || adb shell am task remove $T; sleep 6; sess
adb shell dumpsys activity services $P | grep -E "isForeground|ServiceRecord" | head; adb shell cmd media_session dispatch next; sleep 6; sess
say "reopen: page takes over the running queue"; adb shell am start -W -n $P/.ui.MainActivity | grep Total; sleep 9; ev "document.querySelector('footer').innerText"; sess; plays; shot 08-reopened
say "transcode and seek"
ev "localStorage.setItem('fjolka.quality','normal');location.reload();1"; sleep 8
ev "location.href='/albums/2';1"; sleep 6
ev "[...document.querySelectorAll('main button')].find(b=>/^Alle abspielen/.test((b.innerText.trim()||b.ariaLabel||'')))?.click();1"; sleep 6
adb shell cmd media_session dispatch next; sleep 5; sess
ev "(()=>{const s=[...document.querySelectorAll('footer input[type=range]')];const r=s[0];const set=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;set.call(r,+r.max*0.6);r.dispatchEvent(new Event('input',{bubbles:true}));r.dispatchEvent(new Event('change',{bubbles:true}));return s.map(i=>[i.max,i.value,i.ariaLabel])})()"; sleep 6; sess; ev "document.querySelector('footer').innerText"
say "natural advance of a transcoded song"; ev "(()=>{const s=[...document.querySelectorAll('footer input[type=range]')];const r=s[0];const set=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;set.call(r,+r.max*0.97);r.dispatchEvent(new Event('input',{bubbles:true}));r.dispatchEvent(new Event('change',{bubbles:true}));return s.map(i=>[i.max,i.value,i.ariaLabel])})()"; sleep 14; sess; ev "document.querySelector('footer').innerText"; plays; adb shell cmd statusbar expand-notifications; sleep 3; shot 06b-notification; adb shell cmd statusbar collapse
ev "localStorage.setItem('fjolka.quality','original');1"; adb shell cmd media_session dispatch pause; sleep 3
say "server away"; adb shell am force-stop $P; adb reverse --remove tcp:8090; adb shell am start -W -n $P/.ui.MainActivity | grep Total; sleep 10; shot 09-offline; adb reverse tcp:8090 tcp:8090
say "dark, glut"; adb shell am force-stop $P; adb shell cmd uimode night yes; adb shell am start -W -n $P/.ui.MainActivity | grep Total; sleep 10
ev "Object.keys(localStorage).filter(k=>/theme|mode|palette/i.test(k)).map(k=>k+'='+localStorage[k])"
ev "document.querySelector('header button').click();1"; sleep 3; ev "document.querySelector('footer').innerText"; shot 10-dark
say "cold start by a media key, no activity"; adb shell input keyevent 3; sleep 2; adb shell "kill -9 \$(pidof $P)"; sleep 4; adb logcat -c; adb shell cmd media_session dispatch play; sleep 10; sess; adb shell dumpsys activity services $P | grep -E "isForeground|ServiceRecord" | head -4
adb logcat -d | grep -iE "hardening|ForegroundServiceStart|audio focus" | tail; adb shell cmd media_session dispatch pause; sleep 2; adb shell am force-stop $P
say "car library"; adb logcat -c; adb install -r -t android/app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk
adb shell am instrument -w -r $P.test/androidx.test.runner.AndroidJUnitRunner | grep -vE "INSTRUMENTATION_STATUS: (class|current|id|numtests)"
adb logcat -d -s CarLibraryTest:I | cut -c1-260 | tail -90; plays
adb logcat -d | grep -iE "hardening|ForegroundServiceStart|audio focus" | tail; plays
say crashes; adb logcat -d -b crash | tail -40; adb logcat -d | grep -E "jeansy91" | grep -E " [EF] " | tail -20
emit
