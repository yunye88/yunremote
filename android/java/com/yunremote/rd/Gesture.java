package com.yunremote.rd;

import java.util.Locale;

/**
 * 手势模块：手机上的触摸怎么变成电脑上的一次点击 / 拖动 / 滚轮。
 *
 * 只算坐标、只出 JSON，不碰界面也不碰网络。远控页拿到字符串就丢给 InputChannel。
 */
public final class Gesture {

    private final boolean right;
    private final int moveGapMs;
    private final float[] tmp = new float[2];
    private long lastMoveAt = 0;
    private volatile float nx = 0.5f;
    private volatile float ny = 0.5f;

    public Gesture(boolean rightButton, int moveGapMs) {
        this.right = rightButton;
        this.moveGapMs = moveGapMs;
    }

    /** 按下：一根手指点在画面上。 */
    public String down(float vw, float vh, int bw, int bh, float x, float y) {
        if (!norm(vw, vh, bw, bh, x, y)) return null;
        return fmt("{\"t\":\"d\",\"x\":%.4f,\"y\":%.4f,\"b\":%d}", nx, ny, right ? 3 : 1);
    }

    /** 拖动：间隔太密就丢，免得把上行链路塞满。返回 null 表示这次不发。 */
    public String move(float vw, float vh, int bw, int bh, float x, float y) {
        if (!norm(vw, vh, bw, bh, x, y)) return null;
        long now = System.currentTimeMillis();
        if (now - lastMoveAt < moveGapMs) return null;
        lastMoveAt = now;
        return fmt("{\"t\":\"m\",\"x\":%.4f,\"y\":%.4f}", nx, ny);
    }

    public String up(float vw, float vh, int bw, int bh, float x, float y) {
        if (!norm(vw, vh, bw, bh, x, y)) return null;
        return fmt("{\"t\":\"u\",\"x\":%.4f,\"y\":%.4f,\"b\":%d}", nx, ny, right ? 3 : 1);
    }

    /** 滚轮：落在最后停留的位置上。 */
    public String wheel(int delta) {
        return fmt("{\"t\":\"w\",\"x\":%.4f,\"y\":%.4f,\"d\":%d}", nx, ny, delta);
    }

    /**
     * 屏幕坐标 → 画面内 0~1。
     * 画面按等比缩放居中（和 ImageView 的 FIT_CENTER 同一套算法），黑边外的点夹到边缘，
     * 这样手指划出画面再拖回来不会断触。
     */
    private boolean norm(float vw, float vh, int bw, int bh, float x, float y) {
        if (vw <= 0 || vh <= 0 || bw <= 0 || bh <= 0) return false;
        float s = Math.min(vw / bw, vh / bh);
        float lx = (vw - bw * s) / 2f;
        float ly = (vh - bh * s) / 2f;
        float ax = (x - lx) / (bw * s);
        float ay = (y - ly) / (bh * s);
        tmp[0] = ax < 0 ? 0 : (ax > 1 ? 1 : ax);
        tmp[1] = ay < 0 ? 0 : (ay > 1 ? 1 : ay);
        if (Float.isNaN(tmp[0]) || Float.isNaN(tmp[1])) return false;
        nx = tmp[0];
        ny = tmp[1];
        return true;
    }

    private static String fmt(String pattern, float a, float b, int c) {
        return String.format(Locale.US, pattern, a, b, c);
    }

    private static String fmt(String pattern, float a, float b) {
        return String.format(Locale.US, pattern, a, b);
    }
}
