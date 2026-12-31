package com.yunremote.controller;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.Intent;
import android.content.res.Configuration;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.os.Bundle;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.Surface;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.view.WindowManager;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.TextView;

import com.yunremote.rd.FrameDecoder;
import com.yunremote.rd.Gesture;
import com.yunremote.rd.H264Channel;
import com.yunremote.rd.InputChannel;
import com.yunremote.rd.ScreenStream;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.Locale;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * 远控画面页：这一页只当「壳」——摆界面、装配模块、把各模块的回报翻成人话。
 *
 * 真正的能力都挂在下面五个可替换的模块上（com.yunremote.rd）：
 *   H264Channel   拉裸 H.264 长连接 → 切 NAL → 手机硬解 → 直接画进 Surface（首选）
 *   ScreenStream  拉 MJPEG 长连接、切帧（电脑端没有 ffmpeg 或硬解不可用时的兼容路）
 *   FrameDecoder  JPEG 解码 + 位图复用池（RGB_565）
 *   InputChannel  键鼠事件合并发送
 *   Gesture       触摸坐标 → 电脑坐标
 * 两条画面路共用同一个壳：选哪一条由 mode 决定，界面上的顶栏、工具条、提示条完全不变。
 */
public class RemoteActivity extends Activity {

    /** 画面模式：先试硬解，不行再退回 MJPEG。 */
    private static final int MODE_AUTO = 0;
    private static final int MODE_H264 = 1;
    private static final int MODE_MJPEG = 2;

    /** 电脑端画面上限：它自己最多 3840，手机端没必要超过 1920。 */
    private static final int MAX_W = 1920;
    private static final int MIN_W = 480;
    private static final int QUALITY = 68;
    private static final int FPS = 15;
    /** 硬解这条路：解码不费 CPU，帧率给足；码率交给电脑端按质量模式自适应。 */
    private static final int H264_FPS = 30;
    private static final int H264_BITRATE = 2600;

    private String host;
    private int port = LanScanner.PORT;
    private String code;
    private String name;
    private boolean inputOn = true;

    private ImageView screen;
    private TextView status;
    private TextView hint;
    private TextView retry;
    private LinearLayout topBar;
    private LinearLayout tools;
    private Bitmap shown;
    private String lastStatusText;

    // 硬解用的画面容器：Surface 上直接显示解码结果，容器只负责按视频宽高比裁剪黑边
    private FitBox stage;
    private SurfaceView surfaceView;
    private volatile Surface surface;
    private volatile int mode = MODE_AUTO;
    /** surface 还没建好时先把「要开画面」这件事记住，等回调来了再开，不然硬解一定失败。 */
    private volatile boolean wantStream = false;

    // 代际：每次重连 +1，旧流线程看到自己不是当代就收工，绝不和新流抢着解码
    private final AtomicInteger gen = new AtomicInteger(0);
    private volatile boolean alive = true;
    private volatile int bw = 0, bh = 0;
    private boolean rightBtn = false;
    private volatile int failCount = 0;
    private volatile boolean lockHintOn = false;
    private volatile boolean reconnectQueued = false;

    private int seen = 0;
    private long tickAt = System.currentTimeMillis();

    private final FrameDecoder decoder = new FrameDecoder();
    private Gesture gesture;
    private InputChannel input;
    private final AtomicBoolean uiPending = new AtomicBoolean(false);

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
        immersive();

        gesture = new Gesture(false, 30);
        input = new InputChannel(inputUrl(), new InputChannel.Warn() {
            public void warn(String msg) {
                RemoteActivity.this.warn(msg);
            }
        });

        build();
        if (inputOn) input.start();
        runStream();
        startLockWatch();
    }

    /**
     * 隔几秒问一次电脑端有没有锁屏。
     * 锁屏时抓屏受限：画面会冻住、点屏幕也不会有反应，用户只会觉得「这软件坏了」。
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
        android.view.Window w = getWindow();
        w.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS);
        w.setStatusBarColor(Color.TRANSPARENT);
        w.setNavigationBarColor(Color.TRANSPARENT);
        View dv = w.getDecorView();
        dv.setSystemUiVisibility(View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION);
    }

    @Override
    protected void onDestroy() {
        alive = false;
        gen.incrementAndGet();
        if (input != null) input.stop();
        if (screen != null) screen.setImageBitmap(null);
        if (shown != null) {
            shown.recycle();
            shown = null;
        }
        surface = null;
        decoder.reset();
        super.onDestroy();
    }

    /** 转屏：像素比变了，按新视口重开一路流，画面才不会被放大糊掉。 */
    @Override
    public void onConfigurationChanged(Configuration nc) {
        super.onConfigurationChanged(nc);
        if (!alive || screen == null) return;
        screen.postDelayed(new Runnable() {
            public void run() {
                if (!alive) return;
                failCount = 0;
                if (retry != null) retry.setVisibility(View.GONE);
                if (status != null) {
                    status.setText("正在按新屏幕取画面…");
                    status.setTextColor(0xFF9DB0C7);
                }
                lastStatusText = null;
                decoder.reset();
                restart();
            }
        }, 320);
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

        // 硬解的画面：MediaCodec 直接往 Surface 里画，解码结果一个字节都不进 Java 堆。
        // 外层的 FitBox 只干一件事——按视频宽高比算自己的尺寸，免得画面被拉伸变形。
        // 两种模式的触摸都走同一个 touch()，坐标算法也一致。
        //
        // 这里必须是 VISIBLE：GONE 的 View 不参与测量布局，SurfaceView 就拿不到 Surface，
        // surfaceCreated 永远不触发——那就成了「一直连接中、服务端一条日志都没有」。
        // 看不见是靠 FitBox 在 aspect=0 时把自己量成 1×1 实现的。
        stage = new FitBox(this);
        stage.setVisibility(View.VISIBLE);
        stage.setOnTouchListener(new View.OnTouchListener() {
            public boolean onTouch(View v, MotionEvent e) {
                return touch(v, e);
            }
        });
        surfaceView = new SurfaceView(this);
        stage.addView(surfaceView, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT));
        surfaceView.getHolder().addCallback(new SurfaceHolder.Callback() {
            public void surfaceCreated(SurfaceHolder h) {
                surface = h.getSurface();
                if (alive && mode != MODE_MJPEG) runStream();
            }

            public void surfaceChanged(SurfaceHolder h, int fmt, int w, int h2) {
                surface = h.getSurface();
            }

            public void surfaceDestroyed(SurfaceHolder h) {
                surface = null;
                // Surface 没了，硬解的流必须停：继续往一块已销毁的 Surface 上画会直接崩
                if (mode == MODE_H264) {
                    mode = MODE_AUTO;
                    gen.incrementAndGet();
                }
            }
        });
        root.addView(stage, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER));

        // 顶栏：返回 · 名字（居中）· 状态
        topBar = Ui.row(this);
        topBar.setBackground(Ui.round(0xB3000000, Ui.dp(this, 18), 0, 0));
        int p = Ui.dp(this, 10);
        topBar.setPadding(p, Ui.dp(this, 8), p, Ui.dp(this, 8));

        TextView back = Ui.label(this, "‹", 24f, 0xFFFFFFFF, false);
        back.setGravity(Gravity.CENTER);
        back.setPadding(Ui.dp(this, 8), 0, Ui.dp(this, 8), 0);
        back.setClickable(true);
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                finish();
            }
        });
        topBar.addView(back);

        LinearLayout mid = Ui.column(this);
        mid.setGravity(Gravity.CENTER);
        TextView nm = Ui.label(this, name == null || name.isEmpty() ? host : name, 13.5f, 0xFFFFFFFF, true);
        nm.setSingleLine(true);
        nm.setGravity(Gravity.CENTER);
        mid.addView(nm);
        status = Ui.label(this, "连接中…", 10.5f, 0xFF9DB0C7, false);
        status.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.topMargin = Ui.dp(this, 1);
        mid.addView(status, slp);
        topBar.addView(mid, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        TextView right = Ui.label(this, inputOn ? "可操作" : "只看画面", 10.5f, 0xFF9DB0C7, false);
        topBar.addView(right);

        final FrameLayout.LayoutParams tlp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.TOP);
        tlp.leftMargin = Ui.dp(this, 10);
        tlp.rightMargin = Ui.dp(this, 10);
        tlp.topMargin = Ui.dp(this, 10);
        root.addView(topBar, tlp);

        // 底栏工具：左/右键、滚轮、键盘。只看画面时整条不出现，免得留个空胶囊。
        final FrameLayout.LayoutParams blp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM);
        blp.leftMargin = Ui.dp(this, 10);
        blp.rightMargin = Ui.dp(this, 10);
        blp.bottomMargin = Ui.dp(this, 22);
        if (inputOn) {
            tools = Ui.row(this);
            tools.setBackground(Ui.round(0xB3000000, Ui.dp(this, 20), 0, 0));
            int tp = Ui.dp(this, 8);
            tools.setPadding(tp, tp, tp, tp);
            tools.setGravity(Gravity.CENTER);

            final TextView lb = pill("左键");
            lb.setOnClickListener(new View.OnClickListener() {
                public void onClick(View v) {
                    rightBtn = !rightBtn;
                    gesture = new Gesture(rightBtn, 30);
                    lb.setText(rightBtn ? "右键" : "左键");
                    lb.setTextColor(rightBtn ? 0xFFFFC46B : 0xFFFFFFFF);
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
            root.addView(tools, blp);
        }

        hint = Ui.label(this, inputOn ? "点一下是左键、拖动是移动" : "只看画面：不发送任何键鼠事件",
                11f, 0xFF8A98AA, false);
        hint.setGravity(Gravity.CENTER);
        final FrameLayout.LayoutParams hlp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM);
        hlp.bottomMargin = Ui.dp(this, 92);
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
                lastStatusText = null;
                restart();
            }
        });
        root.addView(retry, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER));

        // 沉浸式全屏下把内容让开状态栏和手势条：顶栏不压时间，底栏不压手势条
        root.setOnApplyWindowInsetsListener(new View.OnApplyWindowInsetsListener() {
            public WindowInsets onApplyWindowInsets(View v, WindowInsets ins) {
                int top = ins.getSystemWindowInsetTop();
                int bottom = ins.getSystemWindowInsetBottom();
                FrameLayout.LayoutParams a = (FrameLayout.LayoutParams) topBar.getLayoutParams();
                int wantTop = Ui.dp(RemoteActivity.this, 10) + top;
                if (a.topMargin != wantTop) {
                    a.topMargin = wantTop;
                    topBar.setLayoutParams(a);
                }
                if (tools != null) {
                    FrameLayout.LayoutParams c = (FrameLayout.LayoutParams) tools.getLayoutParams();
                    int wantBottom = Ui.dp(RemoteActivity.this, 22) + bottom;
                    if (c.bottomMargin != wantBottom) {
                        c.bottomMargin = wantBottom;
                        tools.setLayoutParams(c);
                    }
                }
                if (hint != null) {
                    FrameLayout.LayoutParams h = (FrameLayout.LayoutParams) hint.getLayoutParams();
                    int wantHint = Ui.dp(RemoteActivity.this, 92) + bottom;
                    if (h.bottomMargin != wantHint) {
                        h.bottomMargin = wantHint;
                        hint.setLayoutParams(h);
                    }
                }
                return ins;
            }
        });

        setContentView(root);
    }

    private TextView pill(String s) {
        TextView t = Ui.label(this, s, 12.5f, 0xFFFFFFFF, true);
        t.setGravity(Gravity.CENTER);
        t.setPadding(Ui.dp(this, 15), Ui.dp(this, 10), Ui.dp(this, 15), Ui.dp(this, 10));
        t.setBackground(Ui.ripple(0x33FFFFFF, Ui.dp(this, 12), Ui.round(0x33FFFFFF, Ui.dp(this, 12), 0, 0)));
        t.setClickable(true);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.rightMargin = Ui.dp(this, 6);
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

    /** 请求宽度按手机实际像素来：竖屏就是屏宽，横屏最多到电脑的 1920，不放不缩正好一像素对一像素。 */
    private int targetWidth() {
        int w = 0;
        if (getWindow() != null && getWindow().getDecorView() != null) {
            w = getWindow().getDecorView().getWidth();
        }
        if (w <= 0) w = getResources().getDisplayMetrics().widthPixels;
        if (w <= 0) w = MAX_W;
        return Math.min(MAX_W, Math.max(MIN_W, w));
    }

    private String streamUrl(int width) {
        return "http://" + host + ":" + port + "/api/rd/stream" + query()
                + "&w=" + width + "&q=" + QUALITY + "&fps=" + FPS;
    }

    private String inputUrl() {
        return "http://" + host + ":" + port + "/api/rd/input" + query();
    }

    /** 请求参数：固定要「这台机器自己的画面」，并带上六位访问码，否则电脑端会回输入访问码的网页。 */
    private String query() {
        StringBuilder sb = new StringBuilder("?code=self");
        if (code != null && code.length() > 0) {
            sb.append("&k=").append(code);
        }
        return sb.toString();
    }

    private boolean still(int g) {
        return alive && g == gen.get();
    }

    private void restart() {
        screen.setImageBitmap(null);
        // 重连时要把下面那层空位图放回来：首帧没到之前得能看见提示文字
        if (screen != null) screen.setVisibility(View.VISIBLE);
        if (shown != null) {
            decoder.offer(shown);
            shown = null;
        }
        bw = 0;
        bh = 0;
        seen = 0;
        tickAt = System.currentTimeMillis();
        runStream();
    }

    /**
     * 挑一条画面路并开起来。
     * 默认先试 H.264 硬解；电脑端明确不给（回 JSON/网页）或者这台手机硬解起不来，
     * 就永久退回 MJPEG。网络抖动不算「失败」，下次重连还会再试一次硬解。
     */
    private void runStream() {
        if (!alive) alive = true;
        if (mode == MODE_MJPEG) {
            startMjpeg();
            return;
        }
        // 硬解必须要一块 Surface；还没建好就先把意图记下，surfaceCreated 会回来接着开
        if (surface == null) {
            wantStream = true;
            // 兜底看门狗：Surface 迟迟建不起来（布局异常、机型怪癖）就直接退回兼容画面。
            // 宁可画质差一点，也不能让人对着全黑屏一直等。
            final int g0 = gen.get();
            Thread wd = new Thread(new Runnable() {
                public void run() {
                    try {
                        Thread.sleep(1500);
                    } catch (InterruptedException e) {
                        return;
                    }
                    runOnUiThread(new Runnable() {
                        public void run() {
                            if (still(g0) && surface == null && mode != MODE_MJPEG) {
                                mode = MODE_MJPEG;
                                startMjpeg();
                            }
                        }
                    });
                }
            }, "rd-surface-watch");
            wd.setDaemon(true);
            wd.start();
            return;
        }
        wantStream = false;
        startH264();
    }

    private String h264Url(int width) {
        return "http://" + host + ":" + port + "/api/media/stream" + query()
                + "&codec=h264&raw=annexb&maxw=" + width
                + "&fps=" + H264_FPS + "&bitrate=" + H264_BITRATE;
    }

    /** H.264 硬解这条路。 */
    private void startH264() {
        final int g = gen.incrementAndGet();
        final int want = targetWidth();
        final String url = h264Url(want);
        final Surface sf = surface;
        // MediaFormat 不接受 0 宽高：窗口还没量出来时先给个保守值，第一帧统计到了会自动纠正
        final int hintH = Math.max(240, screenHeightHint());
        Thread t = new Thread(new Runnable() {
            public void run() {
                H264Channel ch = new H264Channel(url, sf, Math.max(16, want), hintH,
                        new H264Channel.Stop() {
                            public boolean stopped() {
                                return !still(g);
                            }
                        },
                        new H264Channel.Stat() {
                            public void onTick(int w, int h, int fps) {
                                tickH264(w, h, fps, g);
                            }

                            public void onIdle() {
                                idleHint(g);
                            }
                        });
                try {
                    ch.run();
                    if (still(g)) fail("画面流结束了（点重试）");
                } catch (ScreenStream.Gate e) {
                    // 电脑端回的不是流：没开「允许远程观看」、要访问码、或者那台机器没有 ffmpeg。
                    // 这几种换什么编码都没用，直接切到兼容画面
                    if (still(g)) {
                        mode = MODE_MJPEG;
                        fail(ScreenStream.pick(e.body));
                    }
                } catch (Throwable e) {
                    if (still(g)) {
                        String msg = String.valueOf(e.getMessage());
                        if (msg.indexOf("硬件解码") >= 0) {
                            // 这台手机的硬解确实不能用，以后别再试了
                            mode = MODE_MJPEG;
                            fail(msg);
                        } else {
                            // 流断了、超时了：模式不降级，下次重连继续走硬解
                            fail(humanError(e));
                        }
                    }
                }
            }
        }, "rd-h264");
        t.setDaemon(true);
        t.start();
    }

    /** 兼容画面（MJPEG）。 */
    private void startMjpeg() {
        final int g = gen.incrementAndGet();
        final String url = streamUrl(targetWidth());
        Thread t = new Thread(new Runnable() {
            public void run() {
                ScreenStream s = new ScreenStream(url,
                        new ScreenStream.Stop() {
                            public boolean stopped() {
                                return !still(g);
                            }
                        },
                        new ScreenStream.Sink() {
                            public void onFrame(byte[] buf, int len) {
                                consume(buf, len, g);
                            }
                        });
                try {
                    s.run();
                } catch (ScreenStream.Gate e) {
                    if (still(g)) fail(ScreenStream.pick(e.body));
                } catch (final Throwable e) {
                    if (still(g)) fail(humanError(e));
                }
            }
        }, "rd-stream");
        t.setDaemon(true);
        t.start();
    }

    /** 硬解每秒回报一次：尺寸、帧率，并顺手把界面切成「硬解」那套。 */
    private void tickH264(final int w, final int h, final int fps, final int g) {
        if (!still(g) || w <= 0 || h <= 0) return;
        bw = w;
        bh = h;
        failCount = 0;
        runOnUiThread(new Runnable() {
            public void run() {
                if (!still(g)) return;
                if (stage != null) {
                    stage.setAspectStable(w / (double) h);
                    if (stage.getVisibility() != View.VISIBLE) {
                        stage.setVisibility(View.VISIBLE);
                    }
                }
                // 第一帧真的上屏了，才把下面那层空的位图收掉（省一层绘制，也让触摸只落在 Surface 上）
                if (screen != null && screen.getVisibility() != View.GONE) {
                    screen.setVisibility(View.GONE);
                }
                if (hint != null) {
                    // 画面回来了，把「电脑锁屏暂停」那句提示收掉
                    lockHintOn = false;
                    if (hint.getVisibility() == View.VISIBLE) {
                        hint.postDelayed(new Runnable() {
                            public void run() {
                                if (hint != null) hint.setVisibility(View.GONE);
                            }
                        }, 3200);
                    }
                }
                if (status != null) {
                    String st = w + "×" + h + " · " + fps + " 帧/秒 · 硬解";
                    if (!st.equals(lastStatusText)) {
                        lastStatusText = st;
                        status.setText(st);
                        status.setTextColor(0xFF7BE0A0);
                    }
                }
            }
        });
    }

    /**
     * 好一会儿没收到画面数据。最常见的原因是电脑锁屏：Windows 锁屏后系统不再给桌面画面，
     * 也可能是被控端黑屏、或者画面流正在重启（换一块屏、切换账号都可能触发）。
     * 这里把原因说清楚，别让人对着黑屏以为软件坏了。
     */
    private void idleHint(final int g) {
        if (!still(g)) return;
        runOnUiThread(new Runnable() {
            public void run() {
                if (!still(g) || hint == null) return;
                lockHintOn = true;
                hint.setText("电脑锁屏或黑屏了，去电脑上解锁，画面会自动回来");
                hint.setTextColor(0xFFFFC46B);
                hint.setVisibility(View.VISIBLE);
            }
        });
    }

    /** 请求的最大宽度按手机实际像素来，别让电脑端按固定 1280 出图再缩回去。 */
    private int screenHeightHint() {
        int h = 0;
        if (getWindow() != null && getWindow().getDecorView() != null) {
            h = getWindow().getDecorView().getHeight();
        }
        if (h <= 0) h = getResources().getDisplayMetrics().heightPixels;
        return h > 0 ? h : 1080;
    }

    /** 解一帧并送上屏幕。解不动的帧直接丢，绝不让一条流因为一张图断掉。 */
    private void consume(byte[] buf, int len, int g) {
        if (!still(g)) return;
        final Bitmap bmp = decoder.decode(buf, len);
        if (bmp == null) return;
        if (!still(g)) {
            decoder.offer(bmp);
            return;
        }
        bw = bmp.getWidth();
        bh = bmp.getHeight();
        failCount = 0;

        seen++;
        long now = System.currentTimeMillis();
        int fps = -1;
        if (now - tickAt >= 1000) {
            fps = Math.round(seen * 1000f / (now - tickAt));
            seen = 0;
            tickAt = now;
        }

        // 上一帧还没画到屏幕上就丢掉这帧：排队只会让画面越拖越旧，看起来像卡死
        if (!uiPending.compareAndSet(false, true)) {
            decoder.offer(bmp);
            return;
        }
        final int fpsOut = fps;
        runOnUiThread(new Runnable() {
            public void run() {
                try {
                    if (!still(g)) {
                        decoder.offer(bmp);
                        return;
                    }
                    Bitmap old = shown;
                    screen.setImageBitmap(bmp);
                    shown = bmp;
                    if (old != null) decoder.offer(old);
                    // 从硬解退回兼容画面时，把 Surface 那块收起来、
                    // 否则它会盖在位图上面，看着像「刷新不动」
                    if (stage != null && stage.getVisibility() == View.VISIBLE) {
                        stage.setVisibility(View.GONE);
                        screen.setVisibility(View.VISIBLE);
                    }

                    if (hint != null && hint.getVisibility() == View.VISIBLE) {
                        hint.postDelayed(new Runnable() {
                            public void run() {
                                if (hint != null) hint.setVisibility(View.GONE);
                            }
                        }, 3200);
                    }
                    if (fpsOut >= 0 && status != null) {
                        String st = bw + "×" + bh + " · " + fpsOut + " 帧/秒";
                        if (!st.equals(lastStatusText)) {
                            lastStatusText = st;
                            status.setText(st);
                            status.setTextColor(0xFF7BE0A0);
                        }
                    }
                } finally {
                    uiPending.set(false);
                }
            }
        });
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
                    lastStatusText = null;
                }
                if (retry != null) retry.setVisibility(View.VISIBLE);
                if (!alive || reconnectQueued) return;
                reconnectQueued = true;
                failCount++;
                final int n = failCount;
                long wait = Math.min(30000L, 2500L * n);
                retry.postDelayed(new Runnable() {
                    public void run() {
                        reconnectQueued = false;
                        if (!alive) return;
                        if (retry == null || retry.getVisibility() != View.VISIBLE) return;
                        retry.setVisibility(View.GONE);
                        if (status != null) {
                            status.setText("自动重连（第 " + n + " 次）…");
                            status.setTextColor(0xFF9DB0C7);
                            lastStatusText = null;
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
        final String back = inputOn ? "点一下是左键、拖动是移动" : "只看画面：不发送任何键鼠事件";
        hint.setText(msg.length() > 40 ? msg.substring(0, 40) + "…" : msg);
        hint.setTextColor(0xFFFFC46B);
        hint.postDelayed(new Runnable() {
            public void run() {
                if (hint == null || lockHintOn) return;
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

    // ---------------- 触摸与键鼠 ----------------

    private boolean touch(View v, MotionEvent e) {
        if (!inputOn) return false;
        if (bw <= 0 || bh <= 0) {
            if (e.getActionMasked() == MotionEvent.ACTION_DOWN) warn("还没收到画面，等电脑端出图后再点");
            return false;
        }
        float vw = v.getWidth();
        float vh = v.getHeight();
        int action = e.getActionMasked();
        String json;
        if (action == MotionEvent.ACTION_DOWN) {
            json = gesture.down(vw, vh, bw, bh, e.getX(), e.getY());
        } else if (action == MotionEvent.ACTION_MOVE) {
            json = gesture.move(vw, vh, bw, bh, e.getX(), e.getY());
        } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
            json = gesture.up(vw, vh, bw, bh, e.getX(), e.getY());
        } else {
            json = null;
        }
        if (json != null) input.send(json);
        return true;
    }

    private void wheel(int d) {
        if (!inputOn) return;
        input.send(gesture.wheel(d));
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
                input.send("{\"t\":\"txt\",\"s\":" + quote(s) + "}");
                e.setText("");
            }
        });
        sendRow.addView(sendBtn);
        LinearLayout.LayoutParams srp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        srp.topMargin = Ui.dp(this, 8);
        box.addView(sendRow, srp);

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
                    input.send("{\"t\":\"k\",\"k\":" + quote(key) + "}");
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

    /**
     * 按视频宽高比量自己的容器：只做一件事——把 Surface 裁成不拉伸的大小，居中留黑边。
     * 视频尺寸是解码器从码流里读出来的，拿到之前 aspect = 0，容器不占位置（也就看不见）。
     */
    private static final class FitBox extends FrameLayout {
        private double aspect = 0;

        FitBox(Context c) {
            super(c);
        }

        void setAspect(double a) {
            if (a > 0 && Math.abs(a - aspect) > 0.002) {
                aspect = a;
                requestLayout();
            }
        }

        /**
         * 只在比例变化超过 3% 时才真的改尺寸。
         * 每帧都跟着的解码尺寸会有几个像素的抖动，跟着改会让 Surface 反复销毁重建，
         * 画面就成了「亮一下黑一下」。只有换屏、转屏这种真正的尺寸变化才值得重排。
         */
        void setAspectStable(double a) {
            if (a <= 0) return;
            if (aspect <= 0 || Math.abs(a - aspect) / a > 0.03) {
                aspect = a;
                requestLayout();
            }
        }

        double currentAspect() {
            return aspect;
        }

        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            int pw = MeasureSpec.getSize(widthSpec);
            int ph = MeasureSpec.getSize(heightSpec);
            // 还没拿到视频尺寸时量成 1×1：位置得有、画面不能有。
            // 不能量成 0（SurfaceView 会拿不到 Surface），也不能量成满屏（会盖住提示）。
            if (aspect <= 0 || pw <= 0 || ph <= 0) {
                setMeasuredDimension(1, 1);
                super.onMeasure(MeasureSpec.makeMeasureSpec(1, MeasureSpec.EXACTLY),
                        MeasureSpec.makeMeasureSpec(1, MeasureSpec.EXACTLY));
                return;
            }
            int w, h;
            if (pw / (double) ph > aspect) {
                h = ph;
                w = (int) Math.round(ph * aspect);
            } else {
                w = pw;
                h = (int) Math.round(pw / aspect);
            }
            super.onMeasure(MeasureSpec.makeMeasureSpec(w, MeasureSpec.EXACTLY),
                    MeasureSpec.makeMeasureSpec(h, MeasureSpec.EXACTLY));
            setMeasuredDimension(w, h);
        }
    }
}
