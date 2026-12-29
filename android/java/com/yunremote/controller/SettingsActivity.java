package com.yunremote.controller;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.net.Uri;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;

/**
 * 第二页：设置。账号、外网通道、缓存清理、外观、关于与检查更新。
 * 主页只留设备清单，凡是「配置」和「维护」都收在这一页。
 */
public class SettingsActivity extends Activity {

    private static final String REPO = "yunye88/yunremote";
    private static final String LATEST_API = "https://api.github.com/repos/" + REPO + "/releases/latest";

    private boolean dark;
    private String version = "";
    private boolean receiverOn;

    private TextView meshState, meshBtn;
    private TextView cacheLine;
    private TextView updateState, updateBtn;

    private final BroadcastReceiver meshReceiver = new BroadcastReceiver() {
        public void onReceive(Context c, Intent i) {
            refreshMesh();
        }
    };

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        dark = Ui.dark(this);
        Ui.systemBars(this, dark);
        try {
            version = getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception ignored) {
            version = "4.2.0";
        }
        build();
    }

    @Override
    protected void onResume() {
        super.onResume();
        registerMesh();
        refreshMesh();
        refreshCacheLine();
        checkUpdate(true);
    }

    @Override
    protected void onPause() {
        if (receiverOn) {
            try {
                unregisterReceiver(meshReceiver);
            } catch (Throwable ignored) {
            }
            receiverOn = false;
        }
        super.onPause();
    }

    private void registerMesh() {
        if (receiverOn) return;
        try {
            IntentFilter f = new IntentFilter(MeshVpnService.ACTION_STATE);
            if (android.os.Build.VERSION.SDK_INT >= 33) {
                registerReceiver(meshReceiver, f, Context.RECEIVER_NOT_EXPORTED);
            } else {
                registerReceiver(meshReceiver, f);
            }
            receiverOn = true;
        } catch (Throwable ignored) {
        }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req == Mesh.REQ_VPN) {
            if (res == RESULT_OK) {
                Mesh.start(this);
            } else {
                Ui.toast(this, "没有拿到 VPN 授权，外网通道开不起来");
            }
            refreshMesh();
        }
    }

    private void build() {
        ScrollView sc = new ScrollView(this);
        sc.setBackgroundColor(Ui.bg(dark));
        LinearLayout col = Ui.column(this);
        int p = Ui.dp(this, 18);
        col.setPadding(p, Ui.dp(this, 10), p, Ui.dp(this, 34));
        sc.addView(col);

        // 顶栏
        LinearLayout top = Ui.row(this);
        TextView back = Ui.label(this, "‹ 返回", 14f, Ui.ACCENT, false);
        back.setPadding(0, Ui.dp(this, 8), Ui.dp(this, 8), Ui.dp(this, 8));
        back.setClickable(true);
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                finish();
            }
        });
        top.addView(back, new LinearLayout.LayoutParams(Ui.dp(this, 84),
                ViewGroup.LayoutParams.WRAP_CONTENT));
        TextView title = Ui.label(this, "设置", 16f, Ui.text(dark), true);
        title.setGravity(Gravity.CENTER);
        top.addView(title, new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        top.addView(new View(this), new LinearLayout.LayoutParams(Ui.dp(this, 84), Ui.dp(this, 1)));
        col.addView(top);
        Ui.spacer(col, Ui.dp(this, 12));

        // ---------- 账号 ----------
        col.addView(sectionTitle("账号"));
        LinearLayout acctCard = Ui.cardView(this, dark);
        LinearLayout acctRow = Ui.row(this);
        LinearLayout acctTxt = Ui.column(this);
        String who = Store.acctUser(this);
        boolean in = Store.acctToken(this).length() > 0;
        acctTxt.addView(Ui.label(this, in ? who : "还没登录", 15f, Ui.text(dark), true));
        TextView acctSub = Ui.label(this,
                in ? (("admin".equals(Store.acctRole(this)) ? "管理员" : "成员") + " · " + Store.acctUrl(this))
                        : "登录后能看到自己名下的设备，也能改口令、用恢复码找回",
                12f, Ui.sub(dark), false);
        LinearLayout.LayoutParams aslp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        aslp.topMargin = Ui.dp(this, 4);
        acctTxt.addView(acctSub, aslp);
        acctRow.addView(acctTxt, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        acctRow.addView(Ui.label(this, "›", 20f, Ui.sub(dark), false));
        acctRow.setClickable(true);
        acctRow.setPadding(0, Ui.dp(this, 2), 0, Ui.dp(this, 2));
        acctRow.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                startActivity(new Intent(SettingsActivity.this, AccountActivity.class));
            }
        });
        acctCard.addView(acctRow);
        col.addView(acctCard);
        Ui.spacer(col, Ui.dp(this, 20));

        // ---------- 外网通道 ----------
        col.addView(sectionTitle("外网通道"));
        LinearLayout meshCard = Ui.cardView(this, dark);
        LinearLayout mh = Ui.row(this);
        mh.addView(Ui.label(this, "外网通道", 14.5f, Ui.text(dark), true),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        meshState = Ui.label(this, "", 12f, Ui.sub(dark), false);
        mh.addView(meshState);
        meshCard.addView(mh);
        TextView meshNote = Ui.label(this,
                "不用连 Wi-Fi。开启后手机和家里电脑进同一个虚拟局域网，4G 下直接用 " + Mesh.target() + " 连，全程不开任何公网端口。",
                12f, Ui.sub(dark), false);
        meshNote.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams mnlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        mnlp.topMargin = Ui.dp(this, 6);
        meshCard.addView(meshNote, mnlp);
        meshBtn = Ui.label(this, "开启", 14f, 0xFFFFFFFF, true);
        meshBtn.setGravity(Gravity.CENTER);
        meshBtn.setPadding(Ui.dp(this, 16), Ui.dp(this, 12), Ui.dp(this, 16), Ui.dp(this, 12));
        meshBtn.setClickable(true);
        meshBtn.setFocusable(true);
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        blp.topMargin = Ui.dp(this, 12);
        meshBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                toggleMesh();
            }
        });
        meshCard.addView(meshBtn, blp);
        col.addView(meshCard);
        Ui.spacer(col, Ui.dp(this, 20));

        // ---------- 存储 ----------
        col.addView(sectionTitle("存储"));
        LinearLayout storeCard = Ui.cardView(this, dark);
        LinearLayout cacheRow = Ui.row(this);
        cacheRow.addView(Ui.label(this, "清理缓存", 14.5f, Ui.text(dark), false),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        cacheLine = Ui.label(this, "", 12f, Ui.sub(dark), false);
        cacheRow.addView(cacheLine);
        cacheRow.setClickable(true);
        cacheRow.setPadding(0, Ui.dp(this, 4), 0, Ui.dp(this, 4));
        cacheRow.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                long freed = wipeCache();
                refreshCacheLine();
                Ui.toast(SettingsActivity.this, freed <= 0 ? "缓存已经是空的" : "已清理 " + sizeText(freed));
            }
        });
        storeCard.addView(cacheRow);

        storeCard.addView(divider());

        LinearLayout delRow = Ui.row(this);
        delRow.addView(Ui.label(this, "清除全部设备", 14.5f, Ui.DANGER, false),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        delRow.addView(Ui.label(this, "只清手机里的记录", 12f, Ui.sub(dark), false));
        delRow.setClickable(true);
        delRow.setPadding(0, Ui.dp(this, 4), 0, Ui.dp(this, 4));
        delRow.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                Ui.confirm(SettingsActivity.this, "清除全部设备",
                        "手机里记的地址和访问码会一起删掉，下次要重新连。电脑端不受影响。",
                        "清除", true, new Runnable() {
                            public void run() {
                                Store.clearDevices(SettingsActivity.this);
                                Ui.toast(SettingsActivity.this, "已清除");
                            }
                        });
            }
        });
        storeCard.addView(delRow);

        TextView note = Ui.label(this, "地址、访问码只存在这台手机里，不上传任何服务器。",
                12f, Ui.sub(dark), false);
        note.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams nlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        nlp.topMargin = Ui.dp(this, 10);
        storeCard.addView(note, nlp);
        col.addView(storeCard);
        Ui.spacer(col, Ui.dp(this, 20));

        // ---------- 外观 ----------
        col.addView(sectionTitle("外观"));
        LinearLayout themeCard = Ui.cardView(this, dark);
        themeCard.addView(Ui.label(this, "界面模式", 14.5f, Ui.text(dark), true));
        TextView th = Ui.label(this, "深色模式按分层灰阶做，不是纯黑；选「跟随系统」会跟着手机的深浅自动切。",
                12f, Ui.sub(dark), false);
        th.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams thlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        thlp.topMargin = Ui.dp(this, 6);
        themeCard.addView(th, thlp);
        LinearLayout seg = Ui.row(this);
        LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        slp.topMargin = Ui.dp(this, 14);
        final String[] modes = {"follow", "light", "dark"};
        String[] labels = {"跟随系统", "浅色", "深色"};
        String cur = Store.themeMode(this);
        for (int i = 0; i < modes.length; i++) {
            final String mode = modes[i];
            boolean on = mode.equals(cur);
            TextView b = Ui.label(this, labels[i], 13f, on ? 0xFFFFFFFF : Ui.text(dark), on);
            b.setGravity(Gravity.CENTER);
            b.setPadding(0, Ui.dp(this, 10), 0, Ui.dp(this, 10));
            b.setBackground(on ? Ui.round(Ui.ACCENT, Ui.dp(this, 11), 0, 0)
                    : Ui.round(Ui.field(dark), Ui.dp(this, 11), 0, 0));
            b.setClickable(true);
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
            if (i > 0) lp.leftMargin = Ui.dp(this, 6);
            b.setOnClickListener(new View.OnClickListener() {
                public void onClick(View v) {
                    Store.setThemeMode(SettingsActivity.this, mode);
                    recreate();
                }
            });
            seg.addView(b, lp);
        }
        themeCard.addView(seg, slp);
        col.addView(themeCard);
        Ui.spacer(col, Ui.dp(this, 20));

        // ---------- 关于 ----------
        col.addView(sectionTitle("关于"));
        LinearLayout about = Ui.cardView(this, dark);
        LinearLayout brand = Ui.row(this);
        ImageView logo = new ImageView(this);
        logo.setImageResource(R.drawable.ic_logo);
        int s = Ui.dp(this, 52);
        brand.addView(logo, new LinearLayout.LayoutParams(s, s));
        LinearLayout bx = Ui.column(this);
        LinearLayout.LayoutParams blp2 = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        blp2.leftMargin = Ui.dp(this, 12);
        bx.addView(Ui.label(this, "雲远程", 17f, Ui.text(dark), true));
        TextView vs = Ui.label(this, "v" + version + " · 作者：雲晔", 12f, Ui.sub(dark), false);
        LinearLayout.LayoutParams vlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        vlp.topMargin = Ui.dp(this, 3);
        bx.addView(vs, vlp);
        TextView ds = Ui.label(this, "手机远程控制电脑 · 一套内核三端", 11.5f, Ui.sub(dark), false);
        bx.addView(ds, vlp);
        brand.addView(bx, blp2);
        about.addView(brand);

        about.addView(divider());

        // 检查更新
        LinearLayout upRow = Ui.row(this);
        LinearLayout upTxt = Ui.column(this);
        upTxt.addView(Ui.label(this, "软件更新", 14f, Ui.text(dark), true));
        updateState = Ui.label(this, "正在检查…", 12f, Ui.sub(dark), false);
        LinearLayout.LayoutParams uslp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        uslp.topMargin = Ui.dp(this, 4);
        upTxt.addView(updateState, uslp);
        upRow.addView(upTxt, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        updateBtn = Ui.pill(this, "检查更新");
        updateBtn.setClickable(true);
        updateBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                checkUpdate(false);
            }
        });
        upRow.addView(updateBtn);
        about.addView(upRow);
        TextView upNote = Ui.label(this, "每次进设置会自动向 GitHub 查一次；有新版本点一下就去下载 APK。",
                11.5f, Ui.sub(dark), false);
        upNote.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams unlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        unlp.topMargin = Ui.dp(this, 8);
        about.addView(upNote, unlp);

        about.addView(divider());
        about.addView(linkRow("GitHub 仓库", "github.com/" + REPO, "https://github.com/" + REPO));
        about.addView(divider());
        about.addView(linkRow("开源协议", "AGPL-3.0", "https://www.gnu.org/licenses/agpl-3.0.html"));
        about.addView(divider());
        LinearLayout cop = Ui.row(this);
        cop.setPadding(0, Ui.dp(this, 10), 0, 0);
        cop.addView(Ui.label(this, "电脑端 / 穿透端", 13.5f, Ui.text(dark), false),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        cop.addView(Ui.label(this, "Windows · 飞牛 NAS", 12f, Ui.sub(dark), false));
        about.addView(cop);
        col.addView(about);

        Ui.spacer(col, Ui.dp(this, 24));
        TextView foot = Ui.label(this, "把自己的一台电脑变成私有远控服务器，不需要端口映射。",
                11.5f, Ui.sub(dark), false);
        foot.setGravity(Gravity.CENTER);
        col.addView(foot);

        setContentView(sc);
        refreshCacheLine();
    }

    // ---------------- 外网通道 ----------------

    private void toggleMesh() {
        if (Mesh.on(this)) {
            Mesh.stop(this);
            refreshMesh();
            return;
        }
        if (!Mesh.libReady()) {
            Ui.toast(this, "这版安装包没带上组网内核，重装 arm64 版安装包");
            return;
        }
        Intent prep = Mesh.authIntent(this);
        if (prep != null) {
            startActivityForResult(prep, Mesh.REQ_VPN);
            return;
        }
        Mesh.start(this);
        refreshMesh();
    }

    private void refreshMesh() {
        if (meshState == null || meshBtn == null) return;
        final boolean on = Mesh.on(this);
        String err = Mesh.lastError(this);
        if (!on) {
            meshState.setText(err.length() > 0 ? "未连接" : "未开启");
            meshState.setTextColor(err.length() > 0 ? Ui.DANGER : Ui.sub(dark));
            meshBtn.setText(err.length() > 0 ? "重新开启" : "开启");
            meshBtn.setTextColor(0xFFFFFFFF);
            meshBtn.setBackground(Ui.ripple(0x33FFFFFF, Ui.dp(this, 15),
                    Ui.gradient(0xFF43A0FF, Ui.ACCENT_DEEP, Ui.dp(this, 15))));
            meshBtn.setContentDescription("开启外网通道");
            return;
        }
        meshState.setText("连接中…");
        meshState.setTextColor(Ui.sub(dark));
        meshBtn.setText("关闭");
        meshBtn.setTextColor(Ui.text(dark));
        meshBtn.setBackground(Ui.ripple(dark ? 0x1FFFFFFF : 0x14000000, Ui.dp(this, 14),
                Ui.round(Ui.cardAlt(dark), Ui.dp(this, 14), Ui.line(dark),
                        Math.max(1, Ui.dp(this, 0.5f)))));
        meshBtn.setContentDescription("关闭外网通道");
        new Thread(new Runnable() {
            public void run() {
                final JSONObject st = Mesh.status();
                final boolean running = st.optBoolean("running", false);
                final String ip = st.optString("ip", Mesh.ip(SettingsActivity.this));
                // 通道起来了再验一次「能不能真到电脑」，免得看到「已连接」却连不上
                final String probeErr = running ? Mesh.probe() : null;
                runOnUiThread(new Runnable() {
                    public void run() {
                        if (meshState == null) return;
                        if (!Mesh.on(SettingsActivity.this)) return;
                        if (running) {
                            if (probeErr == null) {
                                meshState.setText("已连接 · " + ip + " · 电脑 " + Mesh.target() + " 已通");
                                meshState.setTextColor(0xFF34C759);
                            } else {
                                meshState.setText("已连接 · " + ip + " · 电脑未通");
                                meshState.setTextColor(Ui.DANGER);
                                Ui.toast(SettingsActivity.this, probeErr);
                            }
                        } else {
                            String e = st.optString("error", "");
                            meshState.setText(e.length() > 0 ? "未连上" : "正准备…");
                            meshState.setTextColor(e.length() > 0 ? Ui.DANGER : Ui.sub(dark));
                        }
                    }
                });
            }
        }, "mesh-status").start();
    }

    // ---------------- 缓存 ----------------

    private void refreshCacheLine() {
        if (cacheLine == null) return;
        long n = cacheBytes();
        cacheLine.setText(n <= 0 ? "空" : sizeText(n));
    }

    private long cacheBytes() {
        long n = 0;
        try {
            n += dirSize(getCacheDir());
        } catch (Throwable ignored) {
        }
        try {
            n += dirSize(getExternalCacheDir());
        } catch (Throwable ignored) {
        }
        return n;
    }

    /** 清掉 cache 目录里的东西，保留目录本身。 */
    private long wipeCache() {
        long before = cacheBytes();
        wipe(getCacheDir());
        try {
            wipe(getExternalCacheDir());
        } catch (Throwable ignored) {
        }
        long after = cacheBytes();
        return Math.max(0, before - after);
    }

    private static long dirSize(File f) {
        if (f == null) return 0;
        if (f.isFile()) return f.length();
        File[] kids = f.listFiles();
        if (kids == null) return 0;
        long n = 0;
        for (File k : kids) n += dirSize(k);
        return n;
    }

    private static void wipe(File f) {
        if (f == null) return;
        File[] kids = f.listFiles();
        if (kids == null) return;
        for (File k : kids) {
            if (k.isDirectory()) {
                wipe(k);
                //noinspection ResultOfMethodCallIgnored
                k.delete();
            } else {
                //noinspection ResultOfMethodCallIgnored
                k.delete();
            }
        }
    }

    private static String sizeText(long bytes) {
        if (bytes < 1024) return bytes + " B";
        double kb = bytes / 1024.0;
        if (kb < 1024) return String.format(java.util.Locale.US, "%.1f KB", kb);
        double mb = kb / 1024.0;
        if (mb < 1024) return String.format(java.util.Locale.US, "%.1f MB", mb);
        return String.format(java.util.Locale.US, "%.2f GB", mb / 1024.0);
    }

    // ---------------- 检查更新 ----------------

    /** auto=true 是进页面自动查（安静）；false 是用户点按钮（要提示结果）。 */
    private void checkUpdate(final boolean auto) {
        if (updateState == null) return;
        if (!auto) updateState.setText("正在检查…");
        Net.get(LATEST_API, null, new Net.Ok() {
            public void run(JSONObject r) {
                final String tag = r.optString("tag_name", "").trim();
                String apkUrl = "";
                JSONArray assets = r.optJSONArray("assets");
                if (assets != null) {
                    for (int i = 0; i < assets.length(); i++) {
                        JSONObject a = assets.optJSONObject(i);
                        if (a == null) continue;
                        String nm = a.optString("name", "");
                        if (nm.toLowerCase(java.util.Locale.US).endsWith(".apk")) {
                            apkUrl = a.optString("browser_download_url", "");
                            break;
                        }
                    }
                }
                final String download = apkUrl;
                String remote = tag.startsWith("v") || tag.startsWith("V") ? tag.substring(1) : tag;
                if (remote.length() == 0) {
                    if (!auto) updateState.setText("没读到最新版本号，稍后重试");
                    return;
                }
                if (compare(remote, version) <= 0) {
                    updateState.setText("已是最新（v" + version + "）");
                    updateState.setTextColor(Ui.sub(dark));
                    return;
                }
                updateState.setText("发现新版本 v" + remote + (download.length() == 0 ? "（这条发布没有 APK）" : "，点右边下载"));
                updateState.setTextColor(Ui.ACCENT);
                updateBtn.setText("下载 v" + remote);
                updateBtn.setOnClickListener(new View.OnClickListener() {
                    public void onClick(View v) {
                        if (download.length() == 0) {
                            openUrl("https://github.com/" + REPO + "/releases");
                        } else {
                            openUrl(download);
                        }
                    }
                });
            }
        }, new Net.Err() {
            public void run(String m) {
                updateState.setText(auto ? "没连上 GitHub，点右边手动再查" : "检查失败：" + m);
                updateState.setTextColor(Ui.sub(dark));
            }
        });
    }

    private void openUrl(String url) {
        try {
            startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(url)));
        } catch (ActivityNotFoundException e) {
            Ui.toast(this, "没有可用的浏览器");
        }
    }

    /** 版本比较：-1 表示 a 旧，0 一样，1 表示 a 新。 */
    private static int compare(String a, String b) {
        int[] x = parts(a);
        int[] y = parts(b);
        int n = Math.max(x.length, y.length);
        for (int i = 0; i < n; i++) {
            int xi = i < x.length ? x[i] : 0;
            int yi = i < y.length ? y[i] : 0;
            if (xi != yi) return xi < yi ? -1 : 1;
        }
        return 0;
    }

    private static int[] parts(String v) {
        String s = v == null ? "" : v.trim();
        while (s.startsWith("v") || s.startsWith("V")) s = s.substring(1);
        String[] raw = s.split("[^0-9]+");
        java.util.List<Integer> out = new java.util.ArrayList<Integer>();
        for (String r : raw) {
            if (r.length() == 0) continue;
            try {
                out.add(Integer.parseInt(r));
            } catch (Exception ignored) {
                out.add(0);
            }
        }
        int[] arr = new int[out.size()];
        for (int i = 0; i < arr.length; i++) arr[i] = out.get(i);
        return arr;
    }

    // ---------------- 零件 ----------------

    private View sectionTitle(String s) {
        TextView t = Ui.label(this, s, 12.5f, Ui.sub(dark), true);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = Ui.dp(this, 8);
        lp.leftMargin = Ui.dp(this, 4);
        t.setLayoutParams(lp);
        return t;
    }

    private View divider() {
        View v = new View(this);
        v.setBackgroundColor(Ui.line(dark));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, Ui.dp(this, 0.5f)));
        lp.topMargin = Ui.dp(this, 12);
        lp.bottomMargin = Ui.dp(this, 12);
        v.setLayoutParams(lp);
        return v;
    }

    private View linkRow(String label, String value, final String url) {
        LinearLayout row = Ui.row(this);
        row.addView(Ui.label(this, label, 13.5f, Ui.text(dark), false),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        row.addView(Ui.label(this, value, 12.5f, Ui.ACCENT, false));
        row.setClickable(true);
        row.setOnClickListener(new View.OnClickListener() {
            public void onClick(View view) {
                openUrl(url);
            }
        });
        return row;
    }
}
