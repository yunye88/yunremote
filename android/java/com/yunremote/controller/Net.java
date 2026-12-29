package com.yunremote.controller;

import android.os.Handler;
import android.os.Looper;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

/**
 * 轻量网络：账号服务的 POST / GET，外加 GitHub 这样的只读 GET。
 * 回调一律回主线程，别让界面在各线程里摸。
 */
final class Net {

    interface Ok {
        void run(JSONObject body);
    }

    interface Err {
        void run(String message);
    }

    private static final Handler MAIN = new Handler(Looper.getMainLooper());

    private Net() {
    }

    /** 组请求体：偶数位是键，奇数位是值。 */
    static JSONObject body(Object... kv) {
        JSONObject o = new JSONObject();
        try {
            for (int i = 0; i + 1 < kv.length; i += 2) {
                o.put(String.valueOf(kv[i]), kv[i + 1]);
            }
        } catch (Exception ignored) {
        }
        return o;
    }

    static void post(final String base, final String path, final JSONObject payload,
                     final String token, final Ok ok, final Err err) {
        final String url = base + path;
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    c = open(url, token);
                    c.setRequestMethod("POST");
                    c.setDoOutput(true);
                    byte[] raw = payload == null ? new byte[0] : payload.toString().getBytes(StandardCharsets.UTF_8);
                    OutputStream os = c.getOutputStream();
                    os.write(raw);
                    os.flush();
                    os.close();
                    deliver(c, ok, err);
                } catch (final Exception e) {
                    fail(err, url, e);
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }, "net-post").start();
    }

    static void get(final String url, final String token, final Ok ok, final Err err) {
        new Thread(new Runnable() {
            public void run() {
                HttpURLConnection c = null;
                try {
                    c = open(url, token);
                    c.setRequestMethod("GET");
                    deliver(c, ok, err);
                } catch (final Exception e) {
                    fail(err, url, e);
                } finally {
                    if (c != null) c.disconnect();
                }
            }
        }, "net-get").start();
    }

    private static HttpURLConnection open(String url, String token) throws Exception {
        HttpURLConnection c = (HttpURLConnection) new URL(url).openConnection();
        c.setConnectTimeout(6000);
        c.setReadTimeout(10000);
        c.setRequestProperty("Accept", "application/json");
        c.setRequestProperty("X-Yun-Client", "安卓端");
        if (token != null && token.length() > 0) {
            c.setRequestProperty("Authorization", "Bearer " + token);
        }
        return c;
    }

    private static void deliver(HttpURLConnection c, Ok ok, Err err) throws Exception {
        final int code = c.getResponseCode();
        InputStream in = code >= 400 ? c.getErrorStream() : c.getInputStream();
        final String text = in == null ? "" : readAll(in);
        JSONObject o;
        try {
            o = new JSONObject(text.length() == 0 ? "{}" : text);
        } catch (Exception e) {
            o = new JSONObject();
        }
        final JSONObject parsed = o;
        if (code >= 200 && code < 300) {
            onMain(new Runnable() {
                public void run() {
                    ok.run(parsed);
                }
            });
        } else {
            String m = parsed.optString("error", "");
            if (m.length() == 0) m = "请求失败（HTTP " + code + "）" + brief(text);
            final String msg = m;
            onMain(new Runnable() {
                public void run() {
                    err.run(msg);
                }
            });
        }
    }

    private static void fail(final Err err, final String url, Exception e) {
        final String msg = human(url, e);
        onMain(new Runnable() {
            public void run() {
                err.run(msg);
            }
        });
    }

    static void onMain(Runnable r) {
        MAIN.post(r);
    }

    /** 取返回体头一小段，把「HTTP 503」补成能看懂的一句。 */
    static String brief(String text) {
        if (text == null) return "";
        String t = text.replaceAll("\\s+", " ").trim();
        if (t.length() == 0) return "";
        return " · " + (t.length() > 90 ? t.substring(0, 90) + "…" : t);
    }

    /** 网络异常翻人话：区分「连不上」「证书不对」「超时」。 */
    static String human(String url, Exception e) {
        String m = e == null ? "" : String.valueOf(e.getMessage());
        String low = m.toLowerCase(java.util.Locale.US);
        if (low.contains("failed to connect") || low.contains("connection refused")
                || low.contains("unreachable") || low.contains("no route")) {
            return "连不上 " + url + "：地址/端口不对，或手机和它不在同一个网络";
        }
        if (low.contains("ssl") || low.contains("certificate") || low.contains("handshake")) {
            return "TLS 握手失败：" + url + "。8443 请用 https://，8090 用 http://";
        }
        if (low.contains("timed out") || low.contains("timeout")) {
            return "等回应超时：" + url + "（对方没在 6 秒内接下连接）";
        }
        return "连不上 " + url + " · " + m;
    }

    private static String readAll(InputStream in) throws Exception {
        ByteArrayOutputStream bo = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) > 0) bo.write(buf, 0, n);
        in.close();
        return new String(bo.toByteArray(), StandardCharsets.UTF_8);
    }
}
