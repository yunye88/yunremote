package com.yunremote.rd;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;

import java.util.concurrent.atomic.AtomicReference;

/**
 * 解码模块：手机端最吃 CPU 的一步。
 *
 * 两条轻量化手段：
 * 1) 统一按 RGB_565 解（一块 1080×607 从 2.6MB 降到 1.3MB，内存和解码时间各减约一半）；
 * 2) 用 inBitmap 把上一帧的像素内存借给这一帧，稳态下不再有每帧一次的大块分配，GC 不再闹。
 *
 * 界面线程把换下来的旧帧丢进邮箱就走，绝不在解码锁上排队——那边一帧要 10ms，
 * 让 UI 等它就会掉帧。
 */
public final class FrameDecoder {

    private final BitmapFactory.Options opts = new BitmapFactory.Options();
    private final AtomicReference<Bitmap> inbox = new AtomicReference<Bitmap>();
    private Bitmap spare;
    private int lastW, lastH;

    public FrameDecoder() {
        opts.inPreferredConfig = Bitmap.Config.RGB_565;
        opts.inMutable = true;   // 只有可变位图能被 inBitmap 复用
        opts.inDither = false;
        opts.inScaled = false;
        opts.inSampleSize = 1;
    }

    /**
     * 解一帧。失败返回 null（坏帧该丢就丢，不要让一条流因为一张图断掉）。
     * 返回的位图可能和别人共用像素内存，调用方不要自行 recycle，用完交给 {@link #offer}。
     */
    public synchronized Bitmap decode(byte[] buf, int len) {
        if (len <= 0) return null;
        drainInbox();

        Bitmap reuse = spare;
        if (reuse != null && !reuse.isRecycled()) {
            opts.inBitmap = reuse;
            try {
                Bitmap b = BitmapFactory.decodeByteArray(buf, 0, len, opts);
                if (b != null) {
                    if (b == reuse) {
                        spare = null;
                    } else {
                        // 尺寸对不上，解码器另起了一块：旧的这张就废了
                        spare = null;
                        if (!reuse.isRecycled()) reuse.recycle();
                    }
                    lastW = b.getWidth();
                    lastH = b.getHeight();
                    return b;
                }
            } catch (Throwable ignored) {
                // inBitmap 与实际尺寸不匹配会抛：这张池子已经没用，丢掉重来
                spare = null;
                if (!reuse.isRecycled()) reuse.recycle();
            } finally {
                opts.inBitmap = null;
            }
        }

        try {
            Bitmap b = BitmapFactory.decodeByteArray(buf, 0, len, opts);
            if (b == null) return null;
            lastW = b.getWidth();
            lastH = b.getHeight();
            return b;
        } catch (Throwable e) {
            return null;
        }
    }

    /** 归还一张已经不在屏幕上画的位图。不阻塞、不加锁，塞进邮箱就返回。 */
    public void offer(Bitmap b) {
        if (b == null || b.isRecycled()) return;
        Bitmap old = inbox.getAndSet(b);
        if (old != null && old != b && !old.isRecycled()) old.recycle();
    }

    /** 帧尺寸变了（转屏 / 电脑端换档位）：旧池作废。 */
    public synchronized void reset() {
        drainInbox();
        if (spare != null && !spare.isRecycled()) spare.recycle();
        spare = null;
        lastW = 0;
        lastH = 0;
    }

    public synchronized int width() {
        return lastW;
    }

    public synchronized int height() {
        return lastH;
    }

    /** 把邮箱里收回来的旧帧转成备用池。只在解码锁内调用。 */
    private void drainInbox() {
        Bitmap b = inbox.getAndSet(null);
        if (b == null) return;
        boolean reusable = !b.isRecycled()
                && b.isMutable()
                && b.getConfig() == Bitmap.Config.RGB_565;
        if (spare != null && spare != b && !spare.isRecycled()) spare.recycle();
        spare = reusable ? b : null;
        if (!reusable && !b.isRecycled()) b.recycle();
    }
}
