package com.yunremote.controller;

import android.content.Context;
import android.os.Handler;
import android.os.Looper;

import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.net.HttpURLConnection;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.net.Socket;
import java.net.URL;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * 同一 Wi-Fi 里找装着自己这套软件的电脑：
 * 先按本机网段并发探 8899，再问 /api/ping 确认是不是「雲远程」。
 * 只读探测，不改对端任何状态。
 */
public final class LanScanner {

    public static final int PORT = 8899;

    public static final class Found {
        public String host;
        public int port = PORT;
        public String name = "";
        public String version = "";
        public boolean lan;
    }

    public interface Listener {
        void onFound(Found f);

        void onFinish(int count);
    }

    private LanScanner() {
    }

    public static String selfIp() {
        try {
            for (NetworkInterface ni : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                if (!ni.isUp() || ni.isLoopback()) continue;
                String n = ni.getName() == null ? "" : ni.getName();
                if (n.startsWith("rmnet") || n.startsWith("dummy")) continue;
                for (InterfaceAddress ia : ni.getInterfaceAddresses()) {
                    InetAddress a = ia.getAddress();
                    if (a instanceof Inet4Address && a.isSiteLocalAddress()) {
                        return a.getHostAddress();
                    }
                }
            }
        } catch (Exception ignored) {
        }
        return null;
    }

    public static void scan(final Context ctx, final Listener listener) {
        final Handler ui = new Handler(Looper.getMainLooper());
        final String self = selfIp();
        final List<String> targets = new ArrayList<String>();
        if (self != null && self.lastIndexOf('.') > 0) {
            String prefix = self.substring(0, self.lastIndexOf('.'));
            for (int i = 1; i <= 254; i++) {
                String ip = prefix + "." + i;
                if (ip.equals(self)) continue;
                targets.add(ip);
            }
        }
        // 把自己所在的本机（电脑可能就是本机？不成立）也放进列表末尾兜底
        if (targets.isEmpty()) {
            ui.post(new Runnable() {
                public void run() {
                    listener.onFinish(0);
                }
            });
            return;
        }

        final ExecutorService pool = Executors.newFixedThreadPool(32);
        final AtomicInteger found = new AtomicInteger(0);
        for (final String ip : targets) {
            pool.execute(new Runnable() {
                public void run() {
                    Found f = probe(ip, PORT);
                    if (f != null) {
                        found.incrementAndGet();
                        final Found ff = f;
                        ui.post(new Runnable() {
                            public void run() {
                                listener.onFound(ff);
                            }
                        });
                    }
                }
            });
        }
        pool.shutdown();
        new Thread(new Runnable() {
            public void run() {
                try {
                    pool.awaitTermination(25, TimeUnit.SECONDS);
                } catch (InterruptedException ignored) {
                }
                ui.post(new Runnable() {
                    public void run() {
                        listener.onFinish(found.get());
                    }
                });
            }
        }).start();
    }

    /** 单独探一台：给首页设备卡显示「在线 / 不在线」用。 */
    public static Found ping(String host, int port) {
        return probe(host, port);
    }

    private static Found probe(String ip, int port) {
        Socket s = new Socket();
        try {
            s.connect(new InetSocketAddress(ip, port), 260);
            s.close();
        } catch (Exception e) {
            try {
                s.close();
            } catch (Exception ignored) {
            }
            return null;
        }
        Found f = new Found();
        f.host = ip;
        f.port = port;
        HttpURLConnection conn = null;
        try {
            URL u = new URL("http://" + ip + ":" + port + "/api/ping");
            conn = (HttpURLConnection) u.openConnection();
            conn.setConnectTimeout(900);
            conn.setReadTimeout(1200);
            conn.setRequestMethod("GET");
            if (conn.getResponseCode() != 200) return null;
            StringBuilder sb = new StringBuilder();
            BufferedReader r = new BufferedReader(new InputStreamReader(conn.getInputStream(), "utf-8"));
            String line;
            while ((line = r.readLine()) != null) sb.append(line);
            r.close();
            JSONObject o = new JSONObject(sb.toString());
            if (!"yunremote".equals(o.optString("app"))) return null;
            f.name = o.optString("name", "");
            f.version = o.optString("version", "");
            f.lan = o.optBoolean("lan", false);
            return f;
        } catch (Exception e) {
            return null;
        } finally {
            if (conn != null) conn.disconnect();
        }
    }

    /** 把用户粘来的 http://ip:8899/?k=123456 拆成地址与访问码。 */
    public static String[] parseLink(String raw) {
        if (raw == null) return null;
        String s = raw.trim();
        int i = s.indexOf("http");
        if (i >= 0) s = s.substring(i);
        String code = "";
        int q = s.indexOf("k=");
        if (q >= 0) {
            code = s.substring(q + 2);
            int amp = code.indexOf('&');
            if (amp >= 0) code = code.substring(0, amp);
            s = s.substring(0, q);
            if (s.endsWith("?")) s = s.substring(0, s.length() - 1);
        }
        s = s.replace("http://", "").replace("https://", "");
        int slash = s.indexOf('/');
        if (slash >= 0) s = s.substring(0, slash);
        if (s.length() == 0) return null;
        return new String[]{s, code};
    }
}
