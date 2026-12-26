package com.yunremote.controller;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.os.Build;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowManager;
import android.webkit.WebChromeClient;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;

/** 控制页：原生外壳里跑电脑端那套控制界面，全屏沉浸、屏幕常亮。 */
public class RemoteActivity extends Activity {

    private WebView web;
    private ProgressBar bar;
    private LinearLayout errorBox;
    private TextView errorMsg;
    private boolean dark;
    private String url;
    private String code;
    private String host;
    private int port;
    private String name;
    private long lastBack;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        dark = Ui.dark(this);
        Intent in = getIntent();
        host = in.getStringExtra("host");
        port = in.getIntExtra("port", LanScanner.PORT);
        code = in.getStringExtra("code");
        name = in.getStringExtra("name");
        url = "http://" + host + ":" + port + "/?k=" + code;

        Window w = getWindow();
        w.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        w.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS);
        w.setStatusBarColor(Color.BLACK);
        w.setNavigationBarColor(Color.BLACK);
        immersive();

        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(0xFF0B0D11);

        web = new WebView(this);
        web.setBackgroundColor(0xFF0B0D11);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setLoadWithOverviewMode(true);
        s.setUseWideViewPort(true);
        s.setBuiltInZoomControls(false);
        s.setDisplayZoomControls(false);
        s.setMediaPlaybackRequiresUserGesture(false);
        s.setCacheMode(WebSettings.LOAD_NO_CACHE);
        s.setUserAgentString(s.getUserAgentString() + " YunRemoteApp/0.9.4");
        if (Build.VERSION.SDK_INT >= 21) {
            s.setMixedContentMode(WebSettings.MIXED_CONTENT_ALWAYS_ALLOW);
        }
        web.setLongClickable(false);
        web.setHapticFeedbackEnabled(false);
        web.setOnLongClickListener(new View.OnLongClickListener() {
            public boolean onLongClick(View v) {
                return true; // 画面上的长按交给页面自己处理，别弹系统选择菜单
            }
        });

        web.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView v, String u) {
                if (u != null && u.startsWith("http")) return false;
                return true;
            }

            @Override
            public void onPageStarted(WebView v, String u, Bitmap favicon) {
                bar.setVisibility(View.VISIBLE);
                errorBox.setVisibility(View.GONE);
            }

            @Override
            public void onPageFinished(WebView v, String u) {
                bar.setVisibility(View.GONE);
                errorBox.setVisibility(View.GONE);
                touch();
            }

            @Override
            public void onReceivedError(WebView v, int errorCode, String description, String failingUrl) {
                if (failingUrl != null && failingUrl.contains("/api/")) return;
                bar.setVisibility(View.GONE);
                showError(description);
            }
        });

        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public void onProgressChanged(WebView v, int p) {
                if (p >= 100) bar.setVisibility(View.GONE);
            }
        });

        root.addView(web, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));

        bar = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        bar.setMax(100);
        FrameLayout.LayoutParams blp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, Ui.dp(this, 2.5f));
        blp.gravity = Gravity.TOP;
        root.addView(bar, blp);

        root.addView(buildErrorBox(), new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));

        setContentView(root);
        web.loadUrl(url);
    }

    private View buildErrorBox() {
        errorBox = Ui.column(this);
        errorBox.setBackgroundColor(0xFF0B0D11);
        errorBox.setGravity(Gravity.CENTER);
        errorBox.setVisibility(View.GONE);
        int p = Ui.dp(this, 30);
        errorBox.setPadding(p, p, p, p);

        ImageView logo = new ImageView(this);
        logo.setImageResource(R.drawable.ic_logo);
        int s = Ui.dp(this, 72);
        LinearLayout.LayoutParams llp = new LinearLayout.LayoutParams(s, s);
        llp.gravity = Gravity.CENTER_HORIZONTAL;
        errorBox.addView(logo, llp);

        TextView t = Ui.label(this, "连不上这台电脑", 18f, 0xFFF2F4F8, true);
        t.setGravity(Gravity.CENTER);
        LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        tlp.gravity = Gravity.CENTER_HORIZONTAL;
        tlp.topMargin = Ui.dp(this, 16);
        errorBox.addView(t, tlp);

        errorMsg = Ui.label(this, "", 13f, 0xFF8B96A6, false);
        errorMsg.setGravity(Gravity.CENTER);
        errorMsg.setLineSpacing(Ui.dp(this, 4), 1f);
        LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        mlp.gravity = Gravity.CENTER_HORIZONTAL;
        mlp.topMargin = Ui.dp(this, 10);
        errorBox.addView(errorMsg, mlp);

        TextView retry = Ui.primaryButton(this, "重试");
        LinearLayout.LayoutParams rlp = new LinearLayout.LayoutParams(
                Ui.dp(this, 160), ViewGroup.LayoutParams.WRAP_CONTENT);
        rlp.gravity = Gravity.CENTER_HORIZONTAL;
        rlp.topMargin = Ui.dp(this, 22);
        retry.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                errorBox.setVisibility(View.GONE);
                web.loadUrl(url);
            }
        });
        errorBox.addView(retry, rlp);

        TextView back = Ui.label(this, "返回", 13.5f, 0xFF8B96A6, false);
        back.setGravity(Gravity.CENTER);
        back.setPadding(0, Ui.dp(this, 14), 0, Ui.dp(this, 6));
        back.setClickable(true);
        back.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                finish();
            }
        });
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        blp.gravity = Gravity.CENTER_HORIZONTAL;
        errorBox.addView(back, blp);
        return errorBox;
    }

    private void showError(String desc) {
        String hint = "请确认手机和电脑在同一个 Wi-Fi，电脑端的「允许手机访问」是打开的。";
        errorMsg.setText((desc == null || desc.isEmpty() ? "" : desc + "\n") + hint);
        errorBox.setVisibility(View.VISIBLE);
    }

    /** 这次连上了：刷新设备列表里的「最近使用」和时间。 */
    private void touch() {
        Device d = new Device(name == null ? host : name, host, port, code);
        d.lastAt = System.currentTimeMillis();
        Store.upsert(this, d);
    }

    private void immersive() {
        Window w = getWindow();
        w.getDecorView().setSystemUiVisibility(
                View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                        | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
                        | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                        | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                        | View.SYSTEM_UI_FLAG_FULLSCREEN
                        | View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY);
    }

    @Override
    public void onWindowFocusChanged(boolean has) {
        super.onWindowFocusChanged(has);
        if (has) immersive();
    }

    @Override
    public void onBackPressed() {
        if (errorBox != null && errorBox.getVisibility() == View.VISIBLE) {
            finish();
            return;
        }
        if (web != null && web.canGoBack()) {
            web.goBack();
            return;
        }
        long now = System.currentTimeMillis();
        if (now - lastBack < 2000) {
            finish();
        } else {
            lastBack = now;
            Ui.toast(this, "再按一次返回，退出控制");
        }
    }

    @Override
    protected void onPause() {
        super.onPause();
        if (web != null) web.onPause();
    }

    @Override
    protected void onResume() {
        super.onResume();
        immersive();
        if (web != null) web.onResume();
    }

    @Override
    protected void onDestroy() {
        if (web != null) {
            web.loadUrl("about:blank");
            web.destroy();
            web = null;
        }
        super.onDestroy();
    }
}
