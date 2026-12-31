package com.yunremote.rd;

import android.media.MediaCodec;
import android.media.MediaFormat;
import android.view.Surface;

import java.io.BufferedInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.ByteBuffer;
import java.util.ArrayDeque;
import java.util.Locale;

/**
 * H264Channel —— 画面流的「硬件解码」版，和 ScreenStream（MJPEG 软件解码）并列，二选一挂到远控页上。
 *
 * 为什么加它：
 *   老路的每一帧都要在 CPU 上做一次 JPEG 解码 + 一张位图拷贝，1080p 下每帧 2.6 MB 内存分配，
 *   帧率一高 GC 就抖，手机发烫、画面也跟不上手。H.264 把这件事交给手机自带的视频解码单元，
 *   解码结果直接画进 Surface，一个像素都不经过 Java，CPU 占用能降一个数量级。
 *
 * 数据怎么走：
 *   电脑端 ffmpeg 抓屏 → 硬编码 → 裸 H.264（Annex-B）→ HTTP 长连接
 *   → 本模块按起始码切出 NAL → 拼成 access unit → MediaCodec → Surface 显示
 *
 * 挂载方式与 ScreenStream 一致：只依赖一个 URL 和一块 Surface，外加一个停表；
 * 自己不碰界面，出问题只抛 IOException，人话留给界面翻。
 */
public final class H264Channel {

    /** 停表：远控页退出或重连时翻成 true，本模块下一圈自己收工。 */
    public interface Stop {
        boolean stopped();
    }

    /** 心跳：每秒回调一次实际解码出来的帧率，界面拿它更新顶栏那行小字。 */
    public interface Stat {
        void onTick(int width, int height, int fps);

        /** 连续一段时间没收到画面数据（电脑锁屏、被控端黑屏、流正在重启）。 */
        void onIdle();
    }

    public static final String MIME = "video/avc";

    /** access unit 队列上限：解码跟不上时宁可丢旧的，也不要越积越旧。 */
    private static final int MAX_QUEUE = 8;
    /** 单个 NAL 上限；1080p 的 IDR 实测一百多 KB，留到 4 MB 已经很宽。 */
    private static final int MAX_NAL = 4 * 1024 * 1024;
    /** 解码器输入缓冲的提示尺寸。 */
    private static final int INPUT_HINT = 512 * 1024;

    private final String url;
    private final Surface surface;
    private final Stop stop;
    private final Stat stat;
    private final int hintW, hintH;

    private MediaCodec codec;
    private MediaCodec.BufferInfo info;
    private volatile boolean decoding;
    private volatile int vw, vh;
    private volatile Throwable fatal;

    /** 解码线程与读流线程之间的队列；只有放/取两处碰它。 */
    private final ArrayDeque<byte[]> aus = new ArrayDeque<byte[]>();
    private final Object lock = new Object();

    /** 最近一组参数集（SPS/PPS，带起始码）。每个 IDR 前都补一份，防编码器只发一次。 */
    private byte[] sps, pps;

    /** SPS 里解析出来的真实分辨率；0 表示还没解析到。 */
    private volatile int spsW, spsH;

    /** 当前 access unit 的暂存区。只在读流这条线程上碰，不用同步。 */
    private byte[] acc = new byte[192 * 1024];
    private int accLen = 0;
    private boolean hasParam = false;

    /** 最近一次排进 access unit 的时间戳（用来判断「是不是没画面了」）。 */
    private volatile long lastAuAt = System.currentTimeMillis();
    /** 这一轮「没画面」只提示一次，画面回来再重新武装。 */
    private volatile boolean idleFired = false;

    public H264Channel(String url, Surface surface, int hintW, int hintH, Stop stop, Stat stat) {
        this.url = url;
        this.surface = surface;
        this.hintW = hintW > 0 ? hintW : 1920;
        this.hintH = hintH > 0 ? hintH : 1080;
        this.stop = stop;
        this.stat = stat;
        this.vw = this.hintW;
        this.vh = this.hintH;
    }

    /** 当前画面尺寸（解码器从码流里读到的真实值）。 */
    public int width() {
        return vw;
    }

    public int height() {
        return vh;
    }

    /**
     * 跑起来，直到流断、停表翻起或解码器报错。
     * 调用方拿一条线程跑本方法即可，内部自己再开一条解码线程。
     */
    public void run() throws IOException {
        HttpURLConnection conn = null;
        try {
            conn = (HttpURLConnection) new URL(url).openConnection();
            conn.setConnectTimeout(8000);
            // 远控是持续推流，读超时给得比 MJPEG 宽一点：硬件编码器偶尔会因为画面剧烈变化
            // 攒一下 GOP，20 秒够它缓过来
            conn.setReadTimeout(25000);
            conn.setUseCaches(false);
            conn.setRequestProperty("Accept", "video/h264");
            InputStream raw = conn.getInputStream();

            String ct = conn.getContentType();
            String low = ct == null ? "" : ct.toLowerCase(Locale.US);
            // 电脑端不给画面流时会回 JSON 或「要访问码」的网页，这时候必须让界面回落 MJPEG，
            // 不能假装接通了然后一直黑屏
            if (!low.contains("h264")) {
                throw new ScreenStream.Gate(ScreenStream.readAll(raw));
            }

            // 解码器不在这里开：先进的解码线程要等 SPS 解析出真实分辨率再 configure，
            // 这样读流线程和开解码器是并行的，不用先停下来等参数集
            info = new MediaCodec.BufferInfo();
            Thread dec = new Thread(new Runnable() {
                public void run() {
                    decodeLoop();
                }
            }, "rd-h264-dec");
            dec.setDaemon(true);
            decoding = true;
            dec.start();

            try {
                pump(raw);
            } finally {
                decoding = false;
                synchronized (lock) {
                    aus.clear();
                    lock.notifyAll();
                }
                dec.interrupt();
                try {
                    dec.join(600);
                } catch (InterruptedException ignored) {
                    Thread.currentThread().interrupt();
                }
            }

            if (fatal != null) {
                throw new IOException("硬件解码失败：" + fatal.getMessage());
            }
        } finally {
            closeCodec();
            if (conn != null) conn.disconnect();
        }
    }

    // ---------------- 解码器 ----------------

    private void openCodec() throws IOException {
        // 等第一组参数集：SPS 里的分辨率才是解码器该配的尺寸。
        // 「按屏幕比例先配一个」在部分机型上会拉伸，甚至直接黑屏不出图，
        // 所以宁可等一会儿（读流线程同时在跑，参数集几毫秒就到）。
        long deadline = System.currentTimeMillis() + 1500;
        while (spsW <= 0 && !stop.stopped() && System.currentTimeMillis() < deadline) {
            try {
                Thread.sleep(10);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                break;
            }
        }
        int w = spsW > 0 ? spsW : hintW;
        int h = spsH > 0 ? spsH : hintH;
        if (spsW > 0 && spsH > 0) {
            vw = spsW;
            vh = spsH;
        }
        try {
            codec = MediaCodec.createDecoderByType(MIME);
        } catch (Throwable t) {
            throw new IOException("这台手机没有可用的 H.264 硬件解码器");
        }
        try {
            MediaFormat f = MediaFormat.createVideoFormat(MIME, w, h);
            f.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, INPUT_HINT);
            // 直接给一块 Surface：解码结果落在图形内存里由显示合成器搬走，不进 Java 堆
            codec.configure(f, surface, null, 0);
            codec.start();
        } catch (Throwable t) {
            throw new IOException("硬件解码器启动失败（" + t.getClass().getSimpleName() + "）");
        }
    }

    private void closeCodec() {
        if (codec == null) return;
        try {
            codec.stop();
        } catch (Throwable ignored) {
        }
        try {
            codec.release();
        } catch (Throwable ignored) {
        }
        codec = null;
    }

    /** 解码线程：先把解码器按 SPS 的真实分辨率配起来，然后取一个 access unit 喂进去、把画面推上屏。 */
    private void decodeLoop() {
        int fpsFrames = 0;
        long tickAt = System.currentTimeMillis();
        try {
            openCodec();
            while (decoding && !stop.stopped()) {
                byte[] au;
                synchronized (lock) {
                    while (aus.isEmpty() && decoding && !stop.stopped()) {
                        try {
                            lock.wait(120);
                        } catch (InterruptedException e) {
                            return;
                        }
                        // 两秒半没有新画面：电脑那边多半锁屏了，或者画面流在重启。
                        // 只提示一次，画面回来（submit）后会自动重新武装。
                        if (!idleFired && stat != null
                                && System.currentTimeMillis() - lastAuAt > 2500) {
                            idleFired = true;
                            try {
                                stat.onIdle();
                            } catch (Throwable ignored) {
                            }
                        }
                    }
                    if (!decoding || stop.stopped()) return;
                    au = aus.poll();
                }
                // 时间戳用单调时钟：解码器只拿它排序，但必须是递增的，
                // 用帧序号的话一旦丢帧就会出现重复 pts，个别机型会因此卡住不出画
                if (au != null) feed(au, System.nanoTime() / 1000);
                fpsFrames += drainOutput();

                long now = System.currentTimeMillis();
                if (now - tickAt >= 1000) {
                    final int fps = (int) Math.round(fpsFrames * 1000.0 / (now - tickAt));
                    if (stat != null && fps > 0) stat.onTick(vw, vh, fps);
                    fpsFrames = 0;
                    tickAt = now;
                }
            }
        } catch (Throwable t) {
            fatal = t;
        }
    }

    /** 把一个 access unit（Annex-B，带起始码）交给解码器。 */
    private void feed(byte[] au, long pts) {
        MediaCodec c = codec;
        if (c == null) return;
        int idx;
        try {
            // 只等 8 ms：等不到说明解码器排满了，这一帧直接丢，
            // 排队只会让画面越来越滞后于手指
            idx = c.dequeueInputBuffer(8000);
        } catch (Throwable t) {
            throw new IllegalStateException(t);
        }
        if (idx < 0) return;
        try {
            ByteBuffer in = c.getInputBuffer(idx);
            in.clear();
            if (au.length > in.capacity()) {
                // 单帧比解码器缓冲还大：把空帧还回去，让 pull 那边继续（一般是码率参数配错了）
                c.queueInputBuffer(idx, 0, 0, pts, 0);
                return;
            }
            in.put(au);
            c.queueInputBuffer(idx, 0, au.length, pts, 0);
        } catch (Throwable t) {
            throw new IllegalStateException(t);
        }
    }

    /** 把解码器里已就绪的画面全部推上屏，返回这一轮推了几帧。 */
    private int drainOutput() {
        MediaCodec c = codec;
        if (c == null) return 0;
        int n = 0;
        while (true) {
            int oi;
            try {
                oi = c.dequeueOutputBuffer(info, 0);
            } catch (Throwable t) {
                throw new IllegalStateException(t);
            }
            if (oi >= 0) {
                // true = 交给 Surface 显示。这一步是零拷贝，解码出来的图形缓冲直接被合成器取走
                c.releaseOutputBuffer(oi, true);
                n++;
                continue;
            }
            if (oi == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                try {
                    MediaFormat of = c.getOutputFormat();
                    if (of.containsKey(MediaFormat.KEY_WIDTH)) vw = of.getInteger(MediaFormat.KEY_WIDTH);
                    if (of.containsKey(MediaFormat.KEY_HEIGHT)) vh = of.getInteger(MediaFormat.KEY_HEIGHT);
                    int cw = of.containsKey("crop-right") ? of.getInteger("crop-right") + 1 : vw;
                    int chh = of.containsKey("crop-bottom") ? of.getInteger("crop-bottom") + 1 : vh;
                    if (cw > 0 && cw <= vw) vw = cw;
                    if (chh > 0 && chh <= vh) vh = chh;
                } catch (Throwable ignored) {
                }
                continue;
            }
            break; // INFO_TRY_AGAIN_LATER：这一轮没有了
        }
        return n;
    }

    // ---------------- 读流与切 NAL ----------------

    /** 读裸流，切出 NAL 并组装成 access unit 塞进队列。 */
    private void pump(InputStream raw) throws IOException {
        BufferedInputStream in = new BufferedInputStream(raw, 64 * 1024);
        Splitter sp = new Splitter();
        byte[] buf = new byte[64 * 1024];
        while (!stop.stopped() && decoding) {
            int n;
            try {
                n = in.read(buf);
            } catch (IOException e) {
                if (stop.stopped()) return;
                throw new IOException("画面流被电脑端关掉了（点重试）");
            }
            if (n < 0) throw new IOException("画面流断开");
            sp.push(buf, 0, n, this);
        }
    }

    /** 收到一个完整 NAL（含 3 字节起始码），按类型决定是攒进当前 AU 还是直接封 AU。 */
    void onNal(byte[] arr, int off, int len) {
        if (len < 4) return;
        int type = arr[off + 3] & 0x1F;
        switch (type) {
            case 7: // SPS
                sps = slice(arr, off, len);
                {
                    int[] wh = Sps.size(sps);
                    if (wh != null && wh[0] > 0 && wh[1] > 0) {
                        spsW = wh[0];
                        spsH = wh[1];
                    }
                }
                pendingOut(arr, off, len);
                hasParam = true;
                break;
            case 8: // PPS
                pps = slice(arr, off, len);
                pendingOut(arr, off, len);
                hasParam = true;
                break;
            case 6: // SEI
            case 9: // AUD
                pendingOut(arr, off, len);
                break;
            case 1: // 非 IDR 片
            case 5: // IDR 片
                // 关键帧是解码器的「重来一次」的锚点：跟它一起到达的参数集必须齐，
                // 否则手机上是绿屏或黑屏，而且不会自己恢复
                if (type == 5 && sps != null && !hasParam) {
                    pendingOut(sps, 0, sps.length);
                    if (pps != null) pendingOut(pps, 0, pps.length);
                }
                pendingOut(arr, off, len);
                submit();
                break;
            default:
                // 其它（填充数据等）与画面无关，丢掉
                break;
        }
    }

    /** 往当前 AU 里追加一段字节（参数集、SEI 或片数据）。 */
    private void pendingOut(byte[] arr, int off, int len) {
        if (accLen + len > MAX_NAL) {
            accLen = 0; // 攒得太大了，说明码流不对，丢掉重来，别把内存吃穿
            hasParam = false;
            return;
        }
        if (accLen + len > acc.length) {
            int cap = Math.max(acc.length * 2, accLen + len);
            byte[] nb = new byte[cap];
            System.arraycopy(acc, 0, nb, 0, accLen);
            acc = nb;
        }
        System.arraycopy(arr, off, acc, accLen, len);
        accLen += len;
    }

    private void submit() {
        if (accLen == 0) return;
        byte[] au = new byte[accLen];
        System.arraycopy(acc, 0, au, 0, accLen);
        accLen = 0;
        hasParam = false;
        lastAuAt = System.currentTimeMillis();
        idleFired = false;
        synchronized (lock) {
            if (aus.size() >= MAX_QUEUE) aus.poll(); // 丢最旧的：宁可跳一段，不要越看越旧
            aus.addLast(au);
            lock.notifyAll();
        }
    }

    private static byte[] slice(byte[] src, int off, int len) {
        byte[] out = new byte[len];
        System.arraycopy(src, off, out, 0, len);
        return out;
    }

    /**
     * 从 SPS 里读出画面分辨率。
     *
     * 为什么要这么做：解码器 configure 的宽高必须跟码流一致。以前按「手机屏幕高度」先配一个
     * （1080×2504 配 1080×606 的流），有些机型能把画面拉满，有些直接把帧丢掉——表现就是
     * 连接正常、日志正常，手机却一直黑着。这里把真值读出来，configure 就不会再猜。
     *
     * 只解到宽高为止，其它字段（VUI 等）一概不看；解析失败返回 null，调用方退回按屏幕比例配。
     */
    static final class Sps {

        static int[] size(byte[] nal) {
            int off = 0;
            if (nal.length > 4 && nal[0] == 0 && nal[1] == 0 && nal[2] == 0 && nal[3] == 1) {
                off = 4;
            } else if (nal.length > 3 && nal[0] == 0 && nal[1] == 0 && nal[2] == 1) {
                off = 3;
            }
            if (nal.length < off + 2) return null;
            Bits b = new Bits(nal, off + 1);
            try {
                b.skip(8);                                   // profile_idc
                b.skip(8);                                   // constraint_setN_flag + reserved
                b.skip(8);                                   // level_idc
                b.ue();                                      // seq_parameter_set_id
                int chroma = 1;
                int profile = nal[off + 1] & 0xFF;
                if (profile == 100 || profile == 110 || profile == 122 || profile == 244
                        || profile == 44 || profile == 83 || profile == 86 || profile == 118
                        || profile == 128 || profile == 138 || profile == 139 || profile == 134
                        || profile == 135) {
                    chroma = b.ue();                          // chroma_format_idc
                    if (chroma == 3) b.skip(1);               // separate_colour_plane_flag
                    b.ue();                                   // bit_depth_luma_minus8
                    b.ue();                                   // bit_depth_chroma_minus8
                    b.skip(1);                                // qpprime_y_zero_transform_bypass_flag
                    if (b.flag() == 1) {                      // seq_scaling_matrix_present_flag
                        int n = chroma != 3 ? 8 : 12;
                        for (int i = 0; i < n; i++) {
                            if (b.flag() == 1) skipScaling(b, i < 6 ? 16 : 64);
                        }
                    }
                }
                b.ue();                                       // log2_max_frame_num_minus4
                int poc = b.ue();                             // pic_order_cnt_type
                if (poc == 0) {
                    b.ue();                                   // log2_max_pic_order_cnt_lsb_minus4
                } else if (poc == 1) {
                    b.skip(1);                                // delta_pic_order_always_zero_flag
                    b.se();                                   // offset_for_non_ref_pic
                    b.se();                                   // offset_for_top_to_bottom_field
                    int k = b.ue();                           // num_ref_frames_in_pic_order_cnt_cycle
                    for (int i = 0; i < k; i++) b.se();
                }
                b.ue();                                       // max_num_ref_frames
                b.skip(1);                                    // gaps_in_frame_num_value_allowed_flag
                int wMbs = b.ue() + 1;                        // pic_width_in_mbs_minus1
                int hMap = b.ue() + 1;                        // pic_height_in_map_units_minus1
                int frameMbs = b.flag();                      // frame_mbs_only_flag
                if (frameMbs == 0) b.skip(1);                 // mb_adaptive_frame_field_flag
                b.skip(1);                                    // direct_8x8_inference_flag
                int cl = 0, cr = 0, ct = 0, cb = 0;
                if (b.flag() == 1) {                          // frame_cropping_flag
                    cl = b.ue();
                    cr = b.ue();
                    ct = b.ue();
                    cb = b.ue();
                }
                int w = wMbs * 16 - (cl + cr) * 2;
                int h = (2 - frameMbs) * hMap * 16 - (ct + cb) * 2;
                if (w <= 0 || h <= 0) return null;
                return new int[]{w, h};
            } catch (Throwable t) {
                return null;
            }
        }

        private static void skipScaling(Bits b, int n) {
            int last = 8, next = 8;
            for (int i = 0; i < n; i++) {
                if (next != 0) next = (last + b.se() + 256) % 256;
                last = next == 0 ? last : next;
            }
        }

        /** 按位读 + 指数哥伦布编码，够读 SPS 就行。 */
        static final class Bits {
            private final byte[] d;
            private final int base;
            private final int nBits;
            private int pos;

            Bits(byte[] d, int base) {
                this.d = d;
                this.base = base;
                this.nBits = Math.max(0, (d.length - base) * 8);
                this.pos = 0;
            }

            int flag() {
                if (pos >= nBits) throw new IllegalStateException("sps eof");
                int v = (d[base + (pos >> 3)] >> (7 - (pos & 7))) & 1;
                pos++;
                return v;
            }

            void skip(int n) {
                pos += n;
                if (pos > nBits) throw new IllegalStateException("sps eof");
            }

            int ue() {
                int z = 0;
                while (flag() == 0) {
                    z++;
                    if (z > 32) throw new IllegalStateException("sps bad ue");
                }
                int v = 0;
                for (int i = 0; i < z; i++) v = (v << 1) | flag();
                return (1 << z) - 1 + v;
            }

            int se() {
                int k = ue();
                return (k & 1) == 1 ? (k + 1) / 2 : -(k / 2);
            }
        }
    }

    /**
     * 按 Annex-B 起始码（00 00 01 / 00 00 00 01）切 NAL。
     *
     * 为什么不逐个字节扫：1080p 每秒几十万字节，逐字节在 Java 里太慢；
     * 这里按块找起始码，并且只在「还没找到起点」时才补扫尾部 3 字节（起始码可能跨块）。
     */
    private static final class Splitter {
        private byte[] b = new byte[256 * 1024];
        private int n = 0;

        void push(byte[] src, int off, int cnt, H264Channel owner) throws IOException {
            if (n + cnt > b.length) {
                int cap = Math.max(b.length * 2, n + cnt);
                if (cap > 8 * 1024 * 1024) cap = Math.max(n + cnt, 8 * 1024 * 1024);
                byte[] nb = new byte[cap];
                System.arraycopy(b, 0, nb, 0, n);
                b = nb;
            }
            System.arraycopy(src, off, b, n, cnt);
            n += cnt;
            if (n > MAX_NAL * 2) throw new IOException("画面数据异常：找不到帧边界");

            int i = 0;
            int start = -1;
            while (true) {
                int s = find(b, i, n);
                if (s < 0) break;
                if (start >= 0) owner.onNal(b, start, s - start);
                start = s;
                i = s + 3;
            }
            if (start >= 0) {
                // 把已确认的那个 NAL 起点之前的数据丢掉，剩下的等后续数据补齐
                System.arraycopy(b, start, b, 0, n - start);
                n -= start;
            } else if (n > 3) {
                // 一个起始码都没见着：只留最后 3 字节（可能是被切断的 00 00 01）
                System.arraycopy(b, n - 3, b, 0, 3);
                n = 3;
            }
        }

        /** 在 b[from,to) 里找起始码，返回起点下标（4 字节版返回其后 3 字节的起点）。 */
        private static int find(byte[] b, int from, int to) {
            int last = to - 3;
            for (int i = from; i < last; i++) {
                if (b[i] == 0 && b[i + 1] == 0 && b[i + 2] == 1) return i;
            }
            return -1;
        }
    }
}
