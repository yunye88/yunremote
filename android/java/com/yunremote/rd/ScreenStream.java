package com.yunremote.rd;

import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.Locale;

/**
 * 画面流模块：拉电脑端的 MJPEG 长连接，切出每一帧 JPEG 交给上游。
 *
 * 挂载方式：由远控页（核心壳）new 出来跑在一条线程上，只依赖一个 URL 和一个停表。
 * 自己不碰界面、不解码，出问题只抛异常，让人话留给界面去翻。
 */
public final class ScreenStream {

    /** 一帧 JPEG。缓冲归本模块复用，回调里别留着，出了回调就会被下一帧覆盖。 */
    public interface Sink {
        void onFrame(byte[] buf, int len);
    }

    /** 停表：远控页退出或重连时把这块牌子翻成 true，本线程下一圈自己走。 */
    public interface Stop {
        boolean stopped();
    }

    /** 电脑端回的不是画面流（网页 / JSON 错误）：把正文带出来，让界面挑一句人话显示。 */
    public static final class Gate extends IOException {
        public final String body;

        public Gate(String body) {
            super("电脑端没给画面流");
            this.body = body == null ? "" : body;
        }
    }

    private static final int MAX_FRAME = 8 * 1024 * 1024;
    private static final int BUF_START = 192 * 1024;

    private final String url;
    private final Stop stop;
    private final Sink sink;

    public ScreenStream(String url, Stop stop, Sink sink) {
        this.url = url;
        this.stop = stop;
        this.sink = sink;
    }

    public void run() throws IOException {
        HttpURLConnection conn = null;
        try {
            conn = (HttpURLConnection) new URL(url).openConnection();
            conn.setConnectTimeout(8000);
            conn.setReadTimeout(20000);
            conn.setRequestProperty("Accept", "multipart/x-mixed-replace");
            InputStream raw = conn.getInputStream();

            String ct = conn.getContentType();
            String ctLow = ct == null ? "" : ct.toLowerCase(Locale.US);
            if (!ctLow.contains("multipart")) {
                throw new Gate(readAll(raw));
            }

            BufferedInputStream in = new BufferedInputStream(raw, BUF_START);
            byte[] buf = new byte[BUF_START];
            while (!stop.stopped()) {
                int len = -1;
                boolean blank = false;
                while (!stop.stopped()) {
                    String line = readLine(in);
                    if (line == null) throw new IOException("画面流被电脑端关掉了（点重试）");
                    String low = line.toLowerCase(Locale.US);
                    if (low.startsWith("content-length:")) {
                        try {
                            len = Integer.parseInt(line.substring(15).trim());
                        } catch (Exception ignored) {
                        }
                    } else if (line.length() == 0) {
                        blank = true;
                        if (len > 0) break;
                    }
                }
                if (!blank || len <= 0) continue;
                if (len > MAX_FRAME) throw new IOException("画面帧异常大（" + len + " 字节）");

                // 缓冲跟着最大帧走，之后每帧都不再分配
                if (buf.length < len) {
                    int cap = Math.max(len, Math.min(MAX_FRAME, buf.length * 2));
                    buf = new byte[cap <= 0 ? len : cap];
                }
                int off = 0;
                while (off < len && !stop.stopped()) {
                    int n = in.read(buf, off, len - off);
                    if (n < 0) throw new IOException("画面流断开");
                    off += n;
                }
                if (stop.stopped()) break;
                sink.onFrame(buf, len);
            }
        } finally {
            if (conn != null) conn.disconnect();
        }
    }

    /** 电脑端回的是网页 / JSON 时，从里面挑一句能读的话出来。 */
    public static String pick(String body) {
        if (body == null) return "电脑端没给画面";
        if (body.contains("访问码")) return "要访问码：回设备页确认六位访问码，并在电脑端「设置 → 手机访问」里打开";
        if (body.contains("允许手机访问")) return "电脑端没打开「允许手机访问」，在电脑上打开后重试";
        String t = body.replaceAll("<[^>]+>", " ").replaceAll("\\s+", " ").trim();
        return t.length() == 0 ? "电脑端没给画面" : t;
    }

    static String readAll(InputStream in) {
        try {
            ByteArrayOutputStream bo = new ByteArrayOutputStream();
            byte[] b = new byte[4096];
            int n;
            while ((n = in.read(b)) > 0) {
                bo.write(b, 0, n);
                if (bo.size() > 8192) break;
            }
            String s = new String(bo.toByteArray(), "UTF-8").trim();
            int i = s.indexOf("\"error\"");
            if (i >= 0) {
                int a = s.indexOf('"', s.indexOf(':', i) + 1);
                int z = s.indexOf('"', a + 1);
                if (a > 0 && z > a) return s.substring(a + 1, z);
            }
            return s.length() > 0 ? s : "对端没给画面";
        } catch (Exception e) {
            return "对端没给画面";
        }
    }

    static String readLine(InputStream in) throws IOException {
        StringBuilder sb = new StringBuilder();
        int c;
        while ((c = in.read()) >= 0) {
            if (c == '\n') break;
            if (c != '\r') sb.append((char) c);
            if (sb.length() > 512) break;
        }
        if (c < 0 && sb.length() == 0) return null;
        return sb.toString();
    }
}
