package com.yunremote.controller;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

/** 设置：外观、设备、关于。 */
public class SettingsActivity extends Activity {

    private boolean dark;
    private String version = "";

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        dark = Ui.dark(this);
        Ui.systemBars(this, dark);
        try {
            version = getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception ignored) {
            version = "0.9.4";
        }
        build();
    }

    private void build() {
        ScrollView sc = new ScrollView(this);
        sc.setBackgroundColor(Ui.bg(dark));
        LinearLayout col = Ui.column(this);
        int p = Ui.dp(this, 18);
        col.setPadding(p, Ui.dp(this, 10), p, Ui.dp(this, 30));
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
        View ph = new View(this);
        top.addView(ph, new LinearLayout.LayoutParams(Ui.dp(this, 84), Ui.dp(this, 1)));
        col.addView(top);
        Ui.spacer(col, Ui.dp(this, 10));

        // 外观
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

        // 账号
        col.addView(sectionTitle("账号"));
        LinearLayout acctCard = Ui.cardView(this, dark);
        LinearLayout acctRow = Ui.row(this);
        LinearLayout acctTxt = Ui.column(this);
        String who = Store.acctUser(this);
        acctTxt.addView(Ui.label(this, who.length() > 0 ? who : "还没登录",
                15f, Ui.text(dark), true));
        TextView acctSub = Ui.label(this,
                who.length() > 0 ? ("登录在 " + Store.acctUrl(this))
                        : "登录后可以看到自己名下的设备，也能改口令、用恢复码找回",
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

        // 设备
        col.addView(sectionTitle("设备与数据"));
        LinearLayout devCard = Ui.cardView(this, dark);
        LinearLayout delRow = Ui.row(this);
        TextView dl = Ui.label(this, "清除全部设备", 14.5f, Ui.DANGER, false);
        delRow.addView(dl, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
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
        devCard.addView(delRow);
        TextView note = Ui.label(this, "地址、访问码只存在这台手机里，不上传任何服务器。",
                12f, Ui.sub(dark), false);
        note.setLineSpacing(Ui.dp(this, 3), 1f);
        LinearLayout.LayoutParams nlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        nlp.topMargin = Ui.dp(this, 8);
        devCard.addView(note, nlp);
        col.addView(devCard);
        Ui.spacer(col, Ui.dp(this, 20));

        // 关于
        col.addView(sectionTitle("关于"));
        LinearLayout about = Ui.cardView(this, dark);
        LinearLayout brand = Ui.row(this);
        ImageView logo = new ImageView(this);
        logo.setImageResource(R.drawable.ic_logo);
        int s = Ui.dp(this, 52);
        brand.addView(logo, new LinearLayout.LayoutParams(s, s));
        LinearLayout bx = Ui.column(this);
        LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        blp.leftMargin = Ui.dp(this, 12);
        TextView nm = Ui.label(this, "雲远程", 17f, Ui.text(dark), true);
        bx.addView(nm);
        TextView vs = Ui.label(this, "v" + version + " · 雲晔", 12f, Ui.sub(dark), false);
        LinearLayout.LayoutParams vlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        vlp.topMargin = Ui.dp(this, 3);
        bx.addView(vs, vlp);
        TextView ds = Ui.label(this, "手机远程控制电脑 · 一套内核三端", 11.5f, Ui.sub(dark), false);
        bx.addView(ds, vlp);
        brand.addView(bx, blp);
        about.addView(brand);

        about.addView(divider());

        about.addView(linkRow("GitHub 仓库", "github.com/yunye88/yunremote",
                "https://github.com/yunye88/yunremote"));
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
    }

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
        TextView v = Ui.label(this, value, 12.5f, Ui.ACCENT, false);
        row.addView(v);
        row.setClickable(true);
        row.setOnClickListener(new View.OnClickListener() {
            public void onClick(View view) {
                try {
                    startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(url)));
                } catch (ActivityNotFoundException e) {
                    Ui.toast(SettingsActivity.this, "没有可用的浏览器");
                }
            }
        });
        return row;
    }
}
