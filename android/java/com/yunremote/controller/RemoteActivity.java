package com.yunremote.controller;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.DialogInterface;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Color;
import android.os.Bundle;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.Locale;
import java.util.concurrent.LinkedBlockingQueue;

/**
 * 远控画面页：全原生。
 *
 * 画面走电脑端的 /api/rd/stream（MJPEG，一路长连接），这里自己解 multipart、自己解 JPEG、
 * 自己映射触摸坐标，不塞 WebView、不打开浏览器。键鼠事件发 /api/rd/input。
 */
public class RemoteActivity extends Activity {

    private static final int QUEUE = 6;

    private String host;
    private int port = 8899;
    private String code;
    private String name;
    private boolean inputOn = true;

    private ImageView screen;
    private TextView status;
    private TextView hint;
    private TextView retry;
    private String lastInputWarn;

    private volatile boolean alive = true;
    private volatile int bw = 0, bh = 0;
    private volatile float lastNx = 0.5f, lastNy = 0.5f;
    private volatile long lastMoveAt = 0;
    private boolean rightBtn = false;
    private volatile int failCount = 0;
    private volatile long lastPostWarnAt = 0;
    private volatile boolean lockHintOn = false;

    private final LinkedBlockingQueue<String> outbox = new LinkedBlockingQueue<String>(QUEUE);
    private final java.util.concurrent.atomic.AtomicBoolean uiPending =
            new java.util.concurrent.atomic.AtomicBoolean(false);

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        Intent in = getIntent();
        host = in.getStringExtra("host");
        port = in.getIntExtra("port", LanScanner.PORT);
        code = in.getStringExtra("code");
        name = in.getStringExtra("name");
        inputOn = in.getBooleanExtra("input", true);
        if (host == null || host.length() == 0) {
            Ui.toast(this, "缺少电脑地址");
            finish();
            return;
        }

        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS);
        getWindow().setStatusBarColor(Color.BLACK);
        getWindow().setNavigationBarColor(Color.BLACK);
        immersive();

        build();
        startSender();
        startStream();
        startLockWatch();
    }

    /**
     * 隔几秒问一次电脑端有没有锁屏。
     * 锁屏时抓屏受限：画面会冻住、点屏幕也不会有反应，用户只会觉得「这软件坏了」。
     * 与其让他猜，不如直接在这里说清楚。
     */
    private void startLockWatch() {
        final android.os.Handler h = new android.os.Handler(getMainLooper());
        final Runnable tick = new Runnable() {
            public void run() {
                if (!alive) return;
                new Thread(new Runnable() {
                    public void run() {
                        if (!alive) return;
                        final boolean locked = probeLocked();
                        runOnUiThread(new Runnable() {
                            public void run() {
                                if (!alive || hint == null) return;
                                if (locked && !lockHintOn) {
                                    lockHintOn = true;
                                    hint.setVisibility(View.VISIBLE);
                                    hint.setText("电脑已锁屏：到电脑上解锁后画面会自动恢复");
                                    hint.setTextColor(0xFFFFC46B);
                                } else if (!locked && lockHintOn) {
                                    lockHintOn = false;
                                    if (inputOn) {
                                        hint.setText("点一下是左键、拖动是移动");
                                        hint.setTextColor(0xFF9DB0C7);
                                    }
                                }
                            }
                        });
                    }
                }, "rd-lock").start();
                if (alive) h.postDelayed(this, 7000);
            }
        };
        h.postDelayed(tick, 6000);
    }

    /** 电脑端 /api/rd/info 里的 locked 字段；拿不到就当没锁（不要误报）。 */
    private boolean probeLocked() {
        HttpURLConnection c = null;
        try {
            c = (HttpURLConnection) new URL("http://" + host + ":" + port + "/api/rd/info").openConnection();
            c.setConnectTimeout(2500);
            c.setReadTimeout(2500);
            String body = readAll(c.getInputStream());
            return body.contains("\"locked\":true");
        } catch (Throwable ignored) {
            return false;
        } finally {
            if (c != null) c.disconnect();
        }
    }

    private void immersive() {
        View dv = getWindow().getDecorView();
        dv.setSystemUiVisibility(View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION);
    }

    @Override
    protected void onDestroy() {
        alive = false;
        if (screen != null) screen.setImageBitmap(null);
        super.onDestroy();
    }

    // ---------------- 界面 ----------------

    private void build() {
        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(0xFF0B0D11);

        screen = new ImageView(this);
        screen.setBackgroundColor(0xFF0B0D11);
        screen.setScaleType(ImageView.ScaleType.FIT_CENTER);
        screen.setOnTouchListener(new View.OnTouchListener() {
            public boolean onTouch(View v, MotionEvent e) {
                return touch(v, e);
            }
        });
        root.addView(screen, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT));

        // 顶栏：返回 + 名字 + 状态
        LinearLayout top = Ui.row(this);
        top.setBackground(Ui.round(0xB3000000, Ui.dp(this, 18), 0, 0));
        int p = Ui.dp(this, 12);
        top.setPadding(p, Ui.dp(this, 8), p, Ui.dp(this, 8));

        TextView back = Ui.label(this, "‹", 24f, 0xFFFFFFFF, false);
        back.setGravity(Gravity.CENTER);
        back.setPadding(Ui.dp(this, 6), 0, Ui.dp(this, 10), 0);
        back.setClickable(true);
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                finish();
            }
        });
        top.addView(back);

        LinearLayout mid = Ui.column(this);
        TextView nm = Ui.label(this, name == null || name.isEmpty() ? host : name, 13.5f, 0xFFFFFFFF, true);
        nm.setSingleLine(true);
        mid.addView(nm);
        status = Ui.label(this, "连接中…", 11f, 0xFF9DB0C7, false);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.topMargin = Ui.dp(this, 2);
        mid.addView(status, slp);
        top.addView(mid, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        TextView right = Ui.label(this, inputOn ? "可操作" : "只看画面", 11f, 0xFF9DB0C7, false);
        top.addView(right);

        FrameLayout.LayoutParams tlp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.TOP);
        tlp.leftMargin = Ui.dp(this, 10);
        tlp.rightMargin = Ui.dp(this, 10);
        tlp.topMargin = Ui.dp(this, 10);
        root.addView(top, tlp);

        // 底栏工具：左/右键、滚轮、键盘
        LinearLayout tools = Ui.row(this);
        tools.setBackground(Ui.round(0xB3000000, Ui.dp(this, 18), 0, 0));
        int tp = Ui.dp(this, 10);
        tools.setPadding(tp, tp, tp, tp);
        if (inputOn) {
            final TextView lb = pill("左键");
            lb.setOnClickListener(new View.OnClickListener() {
                public void onClick(View v) {
                    rightBtn = !rightBtn;
                    lb.setText(rightBtn ? "右键" : "左键");
                }
            });
            tools.addView(lb);

            tools.addView(pillBtn("滚轮↑", new Runnable() {
                public void run() {
                    wheel(-1);
                }
            }));
            tools.addView(pillBtn("滚轮↓", new Runnable() {
                public void run() {
                    wheel(1);
                }
            }));
            tools.addView(pillBtn("键盘", new Runnable() {
                public void run() {
                    keyboard();
                }
            }));
        }
        tools.setGravity(Gravity.CENTER);
        FrameLayout.LayoutParams blp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM);
        blp.leftMargin = Ui.dp(this, 10);
        blp.bottomMargin = Ui.dp(this, 18);
        root.addView(tools, blp);

        hint = Ui.label(this, inputOn ? "点一下是左键、拖动是移动" : "只看画面：不发送任何键鼠事件",
                11f, 0xFF8A98AA, false);
        hint.setGravity(Gravity.CENTER);
        FrameLayout.LayoutParams hlp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM);
        hlp.bottomMargin = Ui.dp(this, 88);
        root.addView(hint, hlp);

        retry = Ui.label(this, "点这里重试", 14f, 0xFFFFFFFF, true);
        retry.setGravity(Gravity.CENTER);
        retry.setPadding(Ui.dp(this, 22), Ui.dp(this, 12), Ui.dp(this, 22), Ui.dp(this, 12));
        retry.setBackground(Ui.round(0xFF2E8BFF, Ui.dp(this, 15), 0, 0));
        retry.setVisibility(View.GONE);
        retry.setClickable(true);
        retry.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                retry.setVisibility(View.GONE);
                status.setText("连接中…");
                status.setTextColor(0xFF9DB0C7);
                restart();
            }
        });
        FrameLayout.LayoutParams rlp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER);
        root.addView(retry, rlp);

        setContentView(root);
    }

    private TextView pill(String s) {
        TextView t = Ui.label(this, s, 12.5f, 0xFFFFFFFF, true);
        t.setGravity(Gravity.CENTER);
        t.setPadding(Ui.dp(this, 14), Ui.dp(this, 9), Ui.dp(this, 14), Ui.dp(this, 9));
        t.setBackground(Ui.ripple(0x33FFFFFF, Ui.dp(this, 12), Ui.round(0x33FFFFFF, Ui.dp(this, 12), 0, 0)));
        t.setClickable(true);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.rightMargin = Ui.dp(this, 8);
        t.setLayoutParams(lp);
        return t;
    }

    private TextView pillBtn(String s, final Runnable action) {
        TextView t = pill(s);
        t.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                action.run();
            }
        });
        return t;
    }

    // ---------------- 画面流 ----------------

    private void restart() {
        alive = false;
        if (screen != null) screen.setImageBitmap(null);
        bw = 0;
        bh = 0;
        alive = true;
        startStream();
    }

    private void startStream() {
        final int width = Math.min(1920, Math.max(960, getResources().getDisplayMetrics().widthPixels));
        Thread t = new Thread(new Runnable() {
            public void run() {
                readStream(width);
            }
        }, "rd-stream");
        t.start();
    }

    private void readStream(int width) {
        HttpURLConnection conn = null;
        try {
            String u = "http://" + host + ":" + port + "/api/rd/stream" + query()
                    + "&w=" + width + "&q=72&fps=15";
            conn = (HttpURLConnection) new URL(u).openConnection();
            conn.setConnectTimeout(8000);
            conn.setReadTimeout(20000);
            conn.setRequestProperty("Accept", "multipart/x-mixed-replace");
            InputStream raw = conn.getInputStream();

            String ct = conn.getContentType();
            String ctLow = ct == null ? "" : ct.toLowerCase(Locale.US);
            // 电脑端回的不是画面流（网页 / JSON 错误）：把里面那句人话挑出来显示。
            // 4.1.2 之前只认 text/*，JSON 错误被当成画面流去解析，最后报「画面流被关掉了」，误导。
            if (!ctLow.contains("multipart")) {
                fail(gateText(readAll(raw)));
                return;
            }
            BufferedInputStream in = new BufferedInputStream(raw, 128 * 1024);
            int seen = 0;
            long tickAt = System.currentTimeMillis();
            while (alive) {
                int len = -1;
                boolean blank = false;
                while (alive) {
                    String line = readLine(in);
                    if (line == null) throw new java.io.IOException("画面流被电脑端关掉了（点重试）");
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
                byte[] buf = new byte[len];
                int off = 0;
                while (off < len && alive) {
                    int n = in.read(buf, off, len - off);
                    if (n < 0) throw new java.io.IOException("画面流断开");
                    off += n;
                }
                if (!alive) break;
                final Bitmap bmp = BitmapFactory.decodeByteArray(buf, 0, len);
                if (bmp == null) continue;
                bw = bmp.getWidth();
                bh = bmp.getHeight();
                seen++;
                failCount = 0; // 收到帧就说明链路是通的，重连计数清零
                final int fps;
                long now = System.currentTimeMillis();
                if (now - tickAt >= 1000) {
                    fps = Math.round(seen * 1000f / (now - tickAt));
                    seen = 0;
                    tickAt = now;
                } else {
                    fps = -1;
                }
                // 上一帧还没画到屏幕上就直接丢掉这帧：手机解码慢的时候，
                // 排队等 UI 线程只会让画面越拖越旧，最后看起来像卡死。
                if (!uiPending.compareAndSet(false, true)) {
                    bmp.recycle();
                    continue;
                }
                runOnUiThread(new Runnable() {
                    public void run() {
                        try {
                            if (!alive) {
                                bmp.recycle();
                                return;
                            }
                            screen.setImageBitmap(bmp);
                            if (hint != null && hint.getVisibility() == View.VISIBLE && bw > 0) {
                                hint.postDelayed(new Runnable() {
                                    public void run() {
                                        if (hint != null) hint.setVisibility(View.GONE);
                                    }
                                }, 3200);
                            }
                            if (fps >= 0 && status != null) {
                                status.setText(fps + " 帧/秒 · " + bw + "×" + bh);
                                status.setTextColor(0xFF7BE0A0);
                            }
                        } finally {
                            uiPending.set(false);
                        }
                    }
                });
            }
        } catch (final Throwable e) {
            if (alive) fail(humanError(e));
        } finally {
            if (conn != null) conn.disconnect();
        }
    }

    /** 请求参数：固定要「这台机器自己的画面」，并带上六位访问码，否则电脑端会回输入访问码的网页。 */
    private String query() {
        StringBuilder sb = new StringBuilder("?code=self");
        if (code != null && code.length() > 0) {
            sb.append("&k=").append(code);
        }
        return sb.toString();
    }

    /** 电脑端回的是人看的网页时，从里面挑一句能读的话出来。 */
    private String gateText(String body) {
        if (body == null) return "电脑端没给画面";
        if (body.contains("访问码")) return "要访问码：回设备页确认六位访问码，并在电脑端「设置 → 手机访问」里打开";
        if (body.contains("允许手机访问")) return "电脑端没打开「允许手机访问」，在电脑上打开后重试";
        String t = body.replaceAll("<[^>]+>", " ").replaceAll("\\s+", " ").trim();
        return t.length() == 0 ? "电脑端没给画面" : t;
    }

    /** 把 Java 的网络异常翻成人话：用户要知道是「没连上」还是「电脑端不让看」。 */
    private String humanError(Throwable e) {
        String m = e == null ? "" : String.valueOf(e.getMessage());
        String low = m.toLowerCase(Locale.US);
        if (low.contains("failed to connect") || low.contains("connection refused")
                || low.contains("econnrefused") || low.contains("no route to host")
                || low.contains("network is unreachable")) {
            String tip = "连不上 " + host + ":" + port + "：电脑没开机、软件没运行，或手机不在同一个 Wi‑Fi";
            if (Mesh.on(this)) {
                String p = Mesh.probe();
                tip = p == null
                        ? "通道是通的，但没连上 " + host + ":" + port + "：确认电脑地址写的是 " + Mesh.target()
                        : p + "（外网通道已开）";
            }
            return tip;
        }
        if (low.contains("timed out") || low.contains("timeout")) {
            return "等画面超时：电脑可能已锁屏/关屏，或「允许远程观看」没打开；到电脑上解锁后再点重试";
        }
        if (low.contains("unable to resolve host") || low.contains("unknownhost")) {
            return "地址解析不了：" + host;
        }
        return m.length() == 0 ? "连不上" : m;
    }

    private void fail(String msg) {
        final String text = msg == null ? "连不上" : msg;
        runOnUiThread(new Runnable() {
            public void run() {
                if (status != null) {
                    status.setText(text.length() > 120 ? text.substring(0, 120) + "…" : text);
                    status.setTextColor(0xFFFF8A8A);
                }
                if (retry != null) retry.setVisibility(View.VISIBLE);
                // 断流自动重连：抓屏偶发失败、Wi-Fi 抖一下不该让用户手动点。
                // 连续失败就拉长间隔，避免在电脑端明显有问题时疯狂重试。
                if (!alive) return;
                failCount++;
                final int n = failCount;
                long wait = Math.min(30000L, 2500L * n);
                retry.postDelayed(new Runnable() {
                    public void run() {
                        if (!alive) return;
                        if (retry == null || retry.getVisibility() != View.VISIBLE) return;
                        retry.setVisibility(View.GONE);
                        if (status != null) {
                            status.setText("自动重连（第 " + n + " 次）…");
                            status.setTextColor(0xFF9DB0C7);
                        }
                        restart();
                    }
                }, wait);
            }
        });
    }

    /** 底部提示条：说清楚「为什么点了没反应」，几秒后自己退回操作说明。 */
    private void warn(String msg) {
        if (hint == null) return;
        final String back = "点一下是左键、拖动是移动";
        hint.setText(msg.length() > 40 ? msg.substring(0, 40) + "…" : msg);
        hint.setTextColor(0xFFFFC46B);
        hint.postDelayed(new Runnable() {
            public void run() {
                if (hint == null) return;
                hint.setText(back);
                hint.setTextColor(0xFF9DB0C7);
            }
        }, 5000);
    }

    private static String readAll(InputStream in) {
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

    private String readLine(InputStream in) throws java.io.IOException {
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

    // ---------------- 触摸与键鼠 ----------------

    private boolean touch(View v, MotionEvent e) {
        if (!inputOn) return false;
        if (bw <= 0 || bh <= 0) {
            // 还没收到任何一帧：点了当然没反应，说清楚，别让人以为手机坏了
            if (e.getActionMasked() == MotionEvent.ACTION_DOWN) warn("还没收到画面，等电脑端出图后再点");
            return false;
        }
        float vw = v.getWidth();
        float vh = v.getHeight();
        if (vw <= 0 || vh <= 0) return false;
        float s = Math.min(vw / bw, vh / bh);
        float lx = (vw - bw * s) / 2f;
        float ly = (vh - bh * s) / 2f;
        float nx = (e.getX() - lx) / (bw * s);
        float ny = (e.getY() - ly) / (bh * s);
        nx = nx < 0 ? 0 : (nx > 1 ? 1 : nx);
        ny = ny < 0 ? 0 : (ny > 1 ? 1 : ny);
        lastNx = nx;
        lastNy = ny;

        int action = e.getActionMasked();
        if (action == MotionEvent.ACTION_DOWN) {
            send(String.format(Locale.US, "{\"t\":\"d\",\"x\":%.4f,\"y\":%.4f,\"b\":%d}",
                    nx, ny, rightBtn ? 3 : 1));
        } else if (action == MotionEvent.ACTION_MOVE) {
            long now = System.currentTimeMillis();
            if (now - lastMoveAt < 40) return true;
            lastMoveAt = now;
            send(String.format(Locale.US, "{\"t\":\"m\",\"x\":%.4f,\"y\":%.4f}", nx, ny));
        } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
            send(String.format(Locale.US, "{\"t\":\"u\",\"x\":%.4f,\"y\":%.4f,\"b\":%d}",
                    nx, ny, rightBtn ? 3 : 1));
        }
        return true;
    }

    private void wheel(int d) {
        if (!inputOn) return;
        send(String.format(Locale.US, "{\"t\":\"w\",\"x\":%.4f,\"y\":%.4f,\"d\":%d}",
                lastNx, lastNy, d));
    }

    private void keyboard() {
        if (!inputOn) return;
        LinearLayout box = Ui.column(this);
        int pad = Ui.dp(this, 14);
        box.setPadding(pad, pad, pad, pad);

        final EditText e = new EditText(this);
        e.setHint("要打在电脑上的字（打完点「发送」）");
        e.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f);
        e.setMinLines(2);
        e.setGravity(Gravity.TOP);
        box.addView(e);

        LinearLayout sendRow = Ui.row(this);
        sendRow.setGravity(Gravity.END);
        TextView sendBtn = pill("发送");
        sendBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                String s = e.getText().toString();
                if (s.length() == 0) return;
                send("{\"t\":\"txt\",\"s\":" + quote(s) + "}");
                e.setText("");
            }
        });
        sendRow.addView(sendBtn);
        LinearLayout.LayoutParams srp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        srp.topMargin = Ui.dp(this, 8);
        box.addView(sendRow, srp);

        // 常用键：受控端没有实体键盘，退格、方向键这些手机上根本发不出来
        addKeyRow(box, new String[]{"Esc", "Tab", "退格", "回车"});
        addKeyRow(box, new String[]{"Ctrl+C", "Ctrl+V", "Ctrl+A", "Ctrl+Z"});
        addKeyRow(box, new String[]{"←", "↑", "↓", "→"});

        new AlertDialog.Builder(this)
                .setTitle("键盘")
                .setView(box)
                .setNegativeButton("关闭", null)
                .show();
    }

    /** 一排按键：标签 -> 发给电脑端的键名。 */
    private void addKeyRow(LinearLayout box, String[] keys) {
        LinearLayout row = Ui.row(this);
        row.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams rlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        rlp.topMargin = Ui.dp(this, 8);
        for (String k : keys) {
            TextView t = pill(k);
            final String key = vkName(k);
            t.setOnClickListener(new View.OnClickListener() {
                public void onClick(View v) {
                    send("{\"t\":\"k\",\"k\":" + quote(key) + "}");
                }
            });
            LinearLayout.LayoutParams lp = (LinearLayout.LayoutParams) t.getLayoutParams();
            lp.weight = 1f;
            lp.width = 0;
            t.setLayoutParams(lp);
            row.addView(t);
        }
        box.addView(row, rlp);
    }

    /** 界面上的标签翻译成电脑端认识的键名。 */
    private String vkName(String label) {
        if (label.equals("退格")) return "Backspace";
        if (label.equals("回车")) return "Enter";
        if (label.equals("←")) return "Left";
        if (label.equals("↑")) return "Up";
        if (label.equals("↓")) return "Down";
        if (label.equals("→")) return "Right";
        return label; // Esc / Tab / Ctrl+C … 电脑端直接认
    }

    private String quote(String s) {
        StringBuilder sb = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"' || c == '\\') sb.append('\\').append(c);
            else if (c == '\n') sb.append("\\n");
            else if (c < 0x20) continue;
            else sb.append(c);
        }
        return sb.append('"').toString();
    }

    // ---------------- 事件发送 ----------------

    private void startSender() {
        Thread t = new Thread(new Runnable() {
            public void run() {
                while (alive) {
                    String body;
                    try {
                        body = outbox.take();
                    } catch (InterruptedException e) {
                        return;
                    }
                    // 把此刻已经排队的事件一起带走：一次 HTTP 发一串事件，
                    // 否则每个触摸点一请求，点快了就排队，手感就是「点了半天没反应」。
                    StringBuilder sb = new StringBuilder(body);
                    String more;
                    while (sb.length() < 1800 && (more = outbox.poll()) != null) {
                        sb.append(',').append(more);
                    }
                    post("[" + sb + "]");
                }
            }
        }, "rd-input");
        t.start();
    }

    /** 移动事件太密就丢最旧的：宁可少发一帧，也不要把链路堵死。 */
    private void send(String json) {
        if (!alive) return;
        if (!outbox.offer(json)) {
            outbox.poll();
            outbox.offer(json);
        }
    }

    private void post(String body) {
        HttpURLConnection c = null;
        try {
            c = (HttpURLConnection) new URL("http://" + host + ":" + port + "/api/rd/input" + query()).openConnection();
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
            String resp = is == null ? "" : readAll(is);
            // 电脑端会在 200 里回 {"ok":false,"error":"…"}，别吞掉，否则用户以为手机失灵
            if (resp.contains("\"ok\":false")) {
                String msg = between(resp, "\"error\":\"", "\"");
                if (msg == null || msg.length() == 0) msg = "电脑端没有接受这次操作";
                if (!msg.equals(lastInputWarn)) {
                    lastInputWarn = msg;
                    warn(msg);
                }
            } else {
                lastInputWarn = null;
            }
        } catch (Throwable e) {
            // 发不出去要吭声：以前这里静默吞掉，用户只觉得「点了没反应」。
            // 限流一下，网络抖动时不刷屏。
            long now = System.currentTimeMillis();
            if (now - lastPostWarnAt > 4000) {
                lastPostWarnAt = now;
                warn("操作没送到电脑端：连不上 " + host + ":" + port);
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
