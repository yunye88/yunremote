package com.yunremote.controller;

import android.app.Activity;
import android.content.Context;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.content.res.ColorStateList;
import android.os.Build;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowManager;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * 一套手写的界面零件：颜色、圆角卡片、按钮、系统栏。
 * 走 Apple HIG 的路子——分层灰阶而不是纯黑，圆角大而克制，靠留白分级，不靠描边堆砌。
 */
public final class Ui {

    public static final int ACCENT = 0xFF2E8BFF;
    public static final int ACCENT_DEEP = 0xFF0A5FF0;
    public static final int DANGER = 0xFFFF5A5F;

    private Ui() {
    }

    // ---------- 深浅 ----------

    public static boolean dark(Context c) {
        String mode = Store.themeMode(c);
        if ("dark".equals(mode)) return true;
        if ("light".equals(mode)) return false;
        int ui = c.getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK;
        return ui == Configuration.UI_MODE_NIGHT_YES;
    }

    public static int bg(boolean d) {
        return d ? 0xFF0B0D11 : 0xFFF2F3F7;
    }

    public static int card(boolean d) {
        return d ? 0xFF15191F : 0xFFFFFFFF;
    }

    public static int cardAlt(boolean d) {
        return d ? 0xFF1C222B : 0xFFF6F7FA;
    }

    public static int text(boolean d) {
        return d ? 0xFFF2F4F8 : 0xFF10131A;
    }

    public static int sub(boolean d) {
        return d ? 0xFF8B96A6 : 0xFF6B7280;
    }

    public static int line(boolean d) {
        return d ? 0x1FFFFFFF : 0x12000000;
    }

    public static int field(boolean d) {
        return d ? 0xFF1E242C : 0xFFEFF1F6;
    }

    public static int accentSoft(boolean d) {
        return d ? 0x2E2E8BFF : 0x1A2E8BFF;
    }

    // ---------- 尺寸 ----------

    public static int dp(Context c, float v) {
        return Math.round(v * c.getResources().getDisplayMetrics().density);
    }

    // ---------- 形状 ----------

    public static GradientDrawable round(int fill, float radius, int strokeColor, int strokeWidth) {
        GradientDrawable g = new GradientDrawable();
        g.setShape(GradientDrawable.RECTANGLE);
        g.setColor(fill);
        g.setCornerRadius(radius);
        if (strokeWidth > 0) g.setStroke(strokeWidth, strokeColor);
        return g;
    }

    public static GradientDrawable gradient(int from, int to, float radius) {
        GradientDrawable g = new GradientDrawable(GradientDrawable.Orientation.TOP_BOTTOM, new int[]{from, to});
        g.setShape(GradientDrawable.RECTANGLE);
        g.setCornerRadius(radius);
        return g;
    }

    public static Drawable ripple(int color, float radius, Drawable content) {
        return new RippleDrawable(ColorStateList.valueOf(color), content, null);
    }

    // ---------- 控件 ----------

    public static TextView label(Context c, CharSequence s, float sp, int color, boolean bold) {
        TextView t = new TextView(c);
        t.setText(s);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color);
        if (bold) t.setTypeface(t.getTypeface(), android.graphics.Typeface.BOLD);
        t.setIncludeFontPadding(false);
        return t;
    }

    public static LinearLayout column(Context c) {
        LinearLayout l = new LinearLayout(c);
        l.setOrientation(LinearLayout.VERTICAL);
        return l;
    }

    public static LinearLayout row(Context c) {
        LinearLayout l = new LinearLayout(c);
        l.setOrientation(LinearLayout.HORIZONTAL);
        l.setGravity(Gravity.CENTER_VERTICAL);
        return l;
    }

    /** 卡片：大圆角 + 极淡描边 + 一点点抬升，深色下不会像一块死板的方块。 */
    public static LinearLayout cardView(Context c, boolean dark) {
        LinearLayout v = column(c);
        v.setBackground(round(card(dark), dp(c, 20), line(dark), Math.max(1, dp(c, 0.5f))));
        int p = dp(c, 16);
        v.setPadding(p, p, p, p);
        if (Build.VERSION.SDK_INT >= 21) v.setElevation(dp(c, dark ? 0 : 3));
        return v;
    }

    /** 主按钮：蓝渐变胶囊。 */
    public static TextView primaryButton(Context c, String s) {
        boolean d = dark(c);
        TextView b = label(c, s, 15.5f, 0xFFFFFFFF, true);
        b.setGravity(Gravity.CENTER);
        b.setPadding(dp(c, 18), dp(c, 15), dp(c, 18), dp(c, 15));
        GradientDrawable body = gradient(0xFF43A0FF, ACCENT_DEEP, dp(c, 15));
        b.setBackground(ripple(0x33FFFFFF, dp(c, 15), body));
        b.setElevation(dp(c, 6));
        b.setClickable(true);
        b.setFocusable(true);
        return b;
    }

    /** 次按钮：浅底 + 描边。 */
    public static TextView ghostButton(Context c, String s) {
        boolean d = dark(c);
        TextView b = label(c, s, 14.5f, text(d), false);
        b.setGravity(Gravity.CENTER);
        b.setPadding(dp(c, 16), dp(c, 12), dp(c, 16), dp(c, 12));
        b.setBackground(ripple(d ? 0x1FFFFFFF : 0x14000000, dp(c, 14),
                round(d ? 0x14FFFFFF : 0xFFFFFFFF, dp(c, 14), line(d), Math.max(1, dp(c, 0.5f)))));
        b.setClickable(true);
        b.setFocusable(true);
        return b;
    }

    /** 小圆点：在线绿、离线灰。 */
    public static View dot(Context c, boolean online) {
        View v = new View(c);
        GradientDrawable g = new GradientDrawable();
        g.setShape(GradientDrawable.OVAL);
        g.setColor(online ? 0xFF34C759 : (dark(c) ? 0xFF5A6472 : 0xFFAEB6C2));
        v.setBackground(g);
        int s = dp(c, 8);
        v.setLayoutParams(new LinearLayout.LayoutParams(s, s));
        return v;
    }

    /** 给已有的圆点换上在线/离线颜色。 */
    public static void paintDot(View v, boolean online) {
        if (v == null) return;
        GradientDrawable g = new GradientDrawable();
        g.setShape(GradientDrawable.OVAL);
        g.setColor(online ? 0xFF34C759 : (dark(v.getContext()) ? 0xFF5A6472 : 0xFFAEB6C2));
        v.setBackground(g);
    }

    /** 徽标胶囊：浅底 + 强调色字。 */
    public static TextView pill(Context c, String s) {
        boolean d = dark(c);
        TextView t = label(c, s, 11.5f, ACCENT, false);
        t.setGravity(Gravity.CENTER);
        t.setPadding(dp(c, 10), dp(c, 5), dp(c, 10), dp(c, 5));
        t.setBackground(round(accentSoft(d), dp(c, 20), 0, 0));
        return t;
    }

    public static void spacer(ViewGroup parent, int h) {
        View v = new View(parent.getContext());
        v.setLayoutParams(new LinearLayout.LayoutParams(1, h));
        parent.addView(v);
    }

    /** 系统栏：背景跟界面同色，图标亮暗跟着深浅走。 */
    public static void systemBars(Activity a, boolean dark) {
        Window w = a.getWindow();
        w.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS);
        w.setStatusBarColor(bg(dark));
        w.setNavigationBarColor(bg(dark));
        View dv = w.getDecorView();
        int flags = dv.getSystemUiVisibility();
        if (Build.VERSION.SDK_INT >= 23) {
            if (dark) flags &= ~View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR;
            else flags |= View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR;
        }
        if (Build.VERSION.SDK_INT >= 26) {
            if (dark) flags &= ~View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR;
            else flags |= View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR;
        }
        dv.setSystemUiVisibility(flags);
    }

    /** 自绘确认框，避免系统 AlertDialog 在深色界面里弹出个白框。 */
    public static void confirm(final Activity a, String title, String msg, String okText,
                               final boolean danger, final Runnable onOk) {
        final boolean d = dark(a);
        final android.app.Dialog dlg = new android.app.Dialog(a);
        dlg.requestWindowFeature(Window.FEATURE_NO_TITLE);
        LinearLayout box = column(a);
        box.setBackground(round(card(d), dp(a, 24), line(d), Math.max(1, dp(a, 0.5f))));
        int p = dp(a, 22);
        box.setPadding(p, p, p, p);

        TextView t = label(a, title, 17f, text(d), true);
        box.addView(t);
        TextView m = label(a, msg, 13.5f, sub(d), false);
        m.setLineSpacing(dp(a, 3), 1f);
        LinearLayout.LayoutParams mlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        mlp.topMargin = dp(a, 10);
        box.addView(m, mlp);

        LinearLayout btns = row(a);
        btns.setGravity(Gravity.END);
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        blp.topMargin = dp(a, 20);
        TextView cancel = ghostButton(a, "取消");
        cancel.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
            }
        });
        TextView ok = primaryButton(a, okText);
        if (danger) ok.setBackground(ripple(0x33FFFFFF, dp(a, 15), round(DANGER, dp(a, 15), 0, 0)));
        ok.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                dlg.dismiss();
                if (onOk != null) onOk.run();
            }
        });
        LinearLayout.LayoutParams lp1 = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp1.rightMargin = dp(a, 10);
        btns.addView(cancel, lp1);
        btns.addView(ok);
        box.addView(btns, blp);

        dlg.setContentView(box);
        Window w = dlg.getWindow();
        if (w != null) {
            w.setBackgroundDrawable(round(0, 0, 0, 0));
            w.setLayout(dp(a, 320), ViewGroup.LayoutParams.WRAP_CONTENT);
        }
        dlg.show();
        if (w != null) w.setLayout(Math.min(dp(a, 360), (int) (a.getResources().getDisplayMetrics().widthPixels * 0.88f)),
                ViewGroup.LayoutParams.WRAP_CONTENT);
    }

    public static void toast(Context c, String s) {
        android.widget.Toast.makeText(c, s, android.widget.Toast.LENGTH_SHORT).show();
    }
}
