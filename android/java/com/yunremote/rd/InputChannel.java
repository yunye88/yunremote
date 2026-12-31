package com.yunremote.rd;

import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.concurrent.LinkedBlockingQueue;

/**
 * 输入模块：把触摸 / 滚轮 / 键盘事件送到电脑端。
 *
 * 两条让手感变好的规矩：
 * 1) 合并发送——排队的事件攒够一次 HTTP 一起带走，点快了不会排成长队；
 * 2) 发不出去要吭声——静默失败在用户眼里就是「点了没反应」。
 */
public final class InputChannel {

    /** 送不出去时回界面一句人话。 */
    public interface Warn {
        void warn(String msg);
    }

    private static final int QUEUE = 6;
    private static final int BATCH_MAX = 1800;

    private final String url;
    private final Warn warn;
    private final LinkedBlockingQueue<String> outbox = new LinkedBlockingQueue<String>(QUEUE);
    private volatile boolean alive = true;
    private volatile long lastWarnAt = 0;
    private String lastMsg;

    public InputChannel(String url, Warn warn) {
        this.url = url;
        this.warn = warn;
    }

    public void start() {
        Thread t = new Thread(new Runnable() {
            public void run() {
                while (alive) {
                    String body;
                    try {
                        body = outbox.take();
                    } catch (InterruptedException e) {
                        return;
                    }
                    StringBuilder sb = new StringBuilder(body);
                    String more;
                    while (sb.length() < BATCH_MAX && (more = outbox.poll()) != null) {
                        sb.append(',').append(more);
                    }
                    post("[" + sb + "]");
                }
            }
        }, "rd-input");
        t.setDaemon(true);
        t.start();
    }

    public void stop() {
        alive = false;
    }

    /** 事件太密就丢最旧的：宁可少发一个点，也不要把链路堵死。 */
    public void send(String json) {
        if (!alive) return;
        if (!outbox.offer(json)) {
            outbox.poll();
            outbox.offer(json);
        }
    }

    private void post(String body) {
        HttpURLConnection c = null;
        try {
            c = (HttpURLConnection) new URL(url).openConnection();
            c.setRequestMethod("POST");
            c.setDoOutput(true);
            c.setConnectTimeout(3000);
            c.setReadTimeout(3000);
            c.setRequestProperty("Content-Type", "application/json; charset=utf-8");
            OutputStream os = c.getOutputStream();
            os.write(body.getBytes("UTF-8"));
            os.close();
            int sc = c.getResponseCode();
            InputStream is = sc >= 400 ? c.getErrorStream() : c.getInputStream();
            String resp = is == null ? "" : ScreenStream.readAll(is);
            // 电脑端会在 200 里回 {"ok":false,"error":"…"}，别吞掉
            if (resp.contains("\"ok\":false")) {
                String msg = between(resp, "\"error\":\"", "\"");
                if (msg == null || msg.length() == 0) msg = "电脑端没有接受这次操作";
                if (!msg.equals(lastMsg)) {
                    lastMsg = msg;
                    warn.warn(msg);
                }
            } else {
                lastMsg = null;
            }
        } catch (Throwable e) {
            long now = System.currentTimeMillis();
            if (now - lastWarnAt > 4000) {
                lastWarnAt = now;
                String h = url;
                try {
                    URL u = new URL(url);
                    h = u.getHost() + ":" + u.getPort();
                } catch (Throwable ignored) {
                }
                warn.warn("操作没送到电脑端：连不上 " + h);
            }
        } finally {
            if (c != null) c.disconnect();
        }
    }

    private static String between(String s, String a, String b) {
        int i = s.indexOf(a);
        if (i < 0) return null;
        i += a.length();
        int j = s.indexOf(b, i);
        return j < 0 ? s.substring(i) : s.substring(i, j);
    }
}
