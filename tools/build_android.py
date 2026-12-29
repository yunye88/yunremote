"""构建安卓控制端 APK。

不依赖 Gradle：aapt2 出资源与 R.java → javac → d8 转 dex → zipalign → apksigner。
需要 C:\\Tools\\android-sdk（build-tools/34.0.0、platforms/android-34）与 JDK 8。

用法：python tools\\build_android.py [--release]
"""
import os
import pathlib
import re
import shutil
import subprocess
import sys
import zipfile

ROOT = pathlib.Path(__file__).resolve().parent.parent
AND = ROOT / "android"
SDK = pathlib.Path(os.environ.get("ANDROID_SDK", r"C:\Tools\android-sdk"))
BT = SDK / "build-tools" / "34.0.0"
PLATFORM = SDK / "platforms" / "android-34" / "android.jar"
JAVA_HOME = pathlib.Path(os.environ.get("JAVA_HOME", r"C:\Users\ZY\Java\jdk8"))
JAVAC = JAVA_HOME / "bin" / "javac.exe"
KEYTOOL = JAVA_HOME / "bin" / "keytool.exe"
# d8 / apksigner 是 Java 11+ 字节码，必须用新一点的运行时；javac 仍用 JDK8（class 52，d8 认）
JAVA17 = pathlib.Path(os.environ.get("JAVA17_HOME", r"C:\Tools\jdk17"))
KEYSTORE = AND / "keystore" / "yunremote.jks"
KS_PASS = "yunremote"
KS_ALIAS = "yunremote"

BUILD = pathlib.Path(os.environ.get("TEMP", r"C:\Windows\Temp")) / "yr-android-build"
DIST = ROOT / "dist"


def run(cmd, env_java=None, **kw):
    env = None
    if env_java is not None:
        env = dict(os.environ)
        env["JAVA_HOME"] = str(env_java)
        env["PATH"] = str(env_java / "bin") + os.pathsep + env.get("PATH", "")
    p = subprocess.run([str(c) for c in cmd], capture_output=True, text=True,
                       encoding="utf-8", errors="replace", env=env, **kw)
    if p.returncode != 0:
        print("命令失败:", " ".join(str(c) for c in cmd))
        print(p.stdout)
        print(p.stderr)
        raise SystemExit(1)
    return p


def version() -> str:
    return (ROOT / "VERSION").read_text(encoding="utf-8").strip()


def version_code(v: str) -> int:
    parts = [int(x) for x in re.findall(r"\d+", v)[:3]]
    while len(parts) < 3:
        parts.append(0)
    return parts[0] * 10000 + parts[1] * 100 + parts[2]


def ensure_keystore():
    if KEYSTORE.exists():
        return
    KEYSTORE.parent.mkdir(parents=True, exist_ok=True)
    print("生成签名密钥 …")
    run([KEYTOOL, "-genkeypair", "-keystore", KEYSTORE, "-alias", KS_ALIAS,
         "-keyalg", "RSA", "-keysize", "2048", "-validity", "10000",
         "-storepass", KS_PASS, "-keypass", KS_PASS,
         "-dname", "CN=YunRemote,OU=yunye88,O=yunye88,L=Xiangyang,ST=Hubei,C=CN"])


def main() -> int:
    for p in (BT / "aapt2.exe", JAVAC, PLATFORM):
        if not p.exists():
            print("缺构建件:", p)
            return 1
    ver = version()
    vcode = version_code(ver)
    print(f"打包安卓端 v{ver} (versionCode {vcode})")

    if BUILD.exists():
        shutil.rmtree(BUILD, ignore_errors=True)
    for d in ("res", "gen", "classes", "dex", "src"):
        (BUILD / d).mkdir(parents=True, exist_ok=True)
    DIST.mkdir(exist_ok=True)
    ensure_keystore()

    # aapt2 是原生程序，读不了仓库路径里的中文，整份工程先搬到纯 ASCII 目录再编
    shutil.copytree(AND / "res", BUILD / "res", dirs_exist_ok=True)
    shutil.copytree(AND / "java", BUILD / "src", dirs_exist_ok=True)
    manifest = BUILD / "AndroidManifest.xml"
    # aapt2 的 --version-code 不会覆盖 manifest 里已写死的值，这里直接改临时副本
    xml = (AND / "AndroidManifest.xml").read_text(encoding="utf-8")
    xml = re.sub(r'android:versionCode="[^"]*"', f'android:versionCode="{vcode}"', xml)
    xml = re.sub(r'android:versionName="[^"]*"', f'android:versionName="{ver}"', xml)
    manifest.write_text(xml, encoding="utf-8")

    # 1) 资源
    run([BT / "aapt2.exe", "compile", "--dir", BUILD / "res", "-o", BUILD / "res.zip"])
    apk_unsigned = BUILD / "unsigned.apk"
    run([BT / "aapt2.exe", "link", "-o", apk_unsigned,
         "-I", PLATFORM,
         "--manifest", manifest,
         "-R", BUILD / "res.zip",
         "--java", BUILD / "gen",
         "--auto-add-overlay",
         "--min-sdk-version", "21",
         "--target-sdk-version", "34",
         "--version-code", str(vcode),
         "--version-name", ver])

    # 2) 编译 Java
    srcs = list((BUILD / "src").rglob("*.java")) + list((BUILD / "gen").rglob("*.java"))
    r = run([JAVAC, "-source", "8", "-target", "8", "-encoding", "UTF-8",
             "-bootclasspath", PLATFORM, "-classpath", PLATFORM,
             "-d", BUILD / "classes", "-nowarn"] + srcs)
    if r.stderr.strip():
        warnings = [l for l in r.stderr.splitlines() if "warning" in l.lower()]
        if warnings:
            print(f"（{len(warnings)} 条编译警告，已忽略）")

    classes = [str(p) for p in (BUILD / "classes").rglob("*.class")]
    print(f"编译 {len(srcs)} 个源文件 → {len(classes)} 个 class")

    # 3) dex：class 数量一多，命令行会超过 Windows 的 8K 限制，
    #    先打成一个 jar 再交给 d8（d8 支持直接吃 jar/zip）。
    jar = BUILD / "classes.jar"
    with zipfile.ZipFile(jar, "w", zipfile.ZIP_DEFLATED) as z:
        for c in classes:
            z.write(c, os.path.relpath(c, BUILD / "classes").replace(os.sep, "/"))
    d8 = BT / "d8.bat"
    run([d8, "--release", "--min-api", "21", "--lib", PLATFORM,
         "--output", BUILD / "dex", str(jar)], env_java=JAVA17)
    dex = BUILD / "dex" / "classes.dex"
    if not dex.exists():
        print("d8 没产出 classes.dex")
        return 1
    print(f"classes.dex {dex.stat().st_size / 1024:.0f}KB")

    # 4) 把 dex 与原生库塞进 apk（aapt2 只放了资源）
    libdir = AND / "lib"
    sos = sorted(libdir.rglob("*.so")) if libdir.exists() else []
    with zipfile.ZipFile(apk_unsigned, "a") as z:
        z.write(dex, "classes.dex")
        for so in sos:
            entry = "lib/" + so.parent.name + "/" + so.name
            # 原样存储：系统按页直接映射，压缩过反而每次启动都要解一次
            zi = zipfile.ZipInfo(entry, date_time=(1980, 1, 1, 0, 0, 0))
            zi.compress_type = zipfile.ZIP_STORED
            zi.external_attr = 0o644 << 16
            z.writestr(zi, so.read_bytes())
    if sos:
        mb = sum(s.stat().st_size for s in sos) / 1048576
        print(f"原生库 {len(sos)} 个（{mb:.1f}MB）："
              + ", ".join(f"{s.parent.name}/{s.name}" for s in sos))
    else:
        print("提示：android/lib 下没有 .so，这个包不含组网内核，只能走局域网")

    # 5) 对齐 + 签名
    aligned = BUILD / "aligned.apk"
    run([BT / "zipalign.exe", "-p", "-f", "4", apk_unsigned, aligned])
    out = DIST / f"YunRemote-{ver}-android.apk"
    if out.exists():
        out.unlink()
    run([BT / "apksigner.bat", "sign",
         "--ks", KEYSTORE, "--ks-key-alias", KS_ALIAS,
         "--ks-pass", f"pass:{KS_PASS}", "--key-pass", f"pass:{KS_PASS}",
         "--min-sdk-version", "21",
         "--out", out, aligned], env_java=JAVA17)
    run([BT / "apksigner.bat", "verify", "--verbose", out], env_java=JAVA17)

    size = out.stat().st_size / 1024
    print(f"完成：{out}  {size:.0f}KB")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

