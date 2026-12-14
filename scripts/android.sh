#!/usr/bin/env bash
# Builds the Android app with the SDK's own tools: android.sh OUTPUT.apk
# The signing key is made once and kept: without it, phones won't take updates.
set -euo pipefail
out=$(realpath -m "$1")
cd "$(dirname "$0")/../android"
sdk=${ANDROID_HOME:-$HOME/Android/Sdk}
data=${LABHUB_DATA:-$HOME/.local/share/labhub}
key=${LABHUB_ANDROID_KEY:-$data/android.keystore}
command -v javac >/dev/null || PATH=/opt/android-studio/jbr/bin:$PATH # Android Studio's own Java
export JAVA_HOME=${JAVA_HOME:-$(dirname "$(dirname "$(readlink -f "$(command -v javac || command -v java)")")")}
tools=$(ls -d "$sdk"/build-tools/*/ 2>/dev/null | sort -V | tail -1)
jar=$(ls "$sdk"/platforms/android-3[5-9]/android.jar 2>/dev/null | sort -V | tail -1)
[ -n "$tools" ] && [ -n "$jar" ] && command -v javac >/dev/null || { echo "android: no Android SDK here" >&2; exit 3; }
tmp=$(mktemp -d)
trap 'rm -rf "${tmp:?}"' EXIT
if [ ! -f "$key" ]; then
  mkdir -p "$(dirname "$key")"
  (umask 077; head -c 24 /dev/urandom | base64 | tr -d '+/=' > "$key.pass"
  keytool -genkeypair -keystore "$key" -storetype PKCS12 -storepass:file "$key.pass" -alias labhub -keyalg RSA -keysize 3072 -validity 12000 -dname CN=labhub >/dev/null 2>&1)
fi
"${tools}aapt2" compile --dir res -o "$tmp/res.zip"
"${tools}aapt2" link -o "$tmp/base.apk" -I "$jar" --manifest AndroidManifest.xml "$tmp/res.zip"
mkdir "$tmp/classes"
javac -nowarn -Xlint:-options -source 8 -target 8 -bootclasspath "$jar:${tools}core-lambda-stubs.jar" -d "$tmp/classes" $(find src -name '*.java') 2> >(grep -v '^Note:' >&2)
"${tools}d8" --release --min-api 26 --lib "$jar" --output "$tmp" $(find "$tmp/classes" -name '*.class')
(cd "$tmp" && python3 -I -c 'import zipfile; z = zipfile.ZipFile("base.apk", "a", zipfile.ZIP_DEFLATED); z.write("classes.dex")')
"${tools}zipalign" -f 4 "$tmp/base.apk" "$tmp/aligned.apk"
mkdir -p "$(dirname "$out")"
"${tools}apksigner" sign --ks "$key" --ks-pass "file:$key.pass" --out "$out" "$tmp/aligned.apk"
rm -f "$out.idsig"
