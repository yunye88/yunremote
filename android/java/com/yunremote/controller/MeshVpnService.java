package com.yunremote.controller;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.net.VpnService;
import android.os.Build;
import android.os.ParcelFileDescriptor;

import com.easytier.jni.EasyTierJNI;

/**
 * 外网通道的 TUN 承载。
 *
 * <p>系统只允许 VpnService 建虚拟网卡，所以这里建好之后把文件描述符交给应用内的组网内核。
 * 路由只放虚拟网段和家里局域网，手机其余流量照旧走运营商，不接管全局。
 */
public class MeshVpnService extends VpnService {

    /** 状态变化的广播动作，界面收到就刷新。 */
    public static final String ACTION_STATE = "com.yunremote.controller.MESH_STATE";
    private static final String CHANNEL = "mesh";
    private static final int NOTIF_ID = 1101;

    private ParcelFileDescriptor tun;
    private volatile boolean alive;

    @Override
    public void onCreate() {
        super.onCreate();
        createChannel();
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String ip = intent == null ? null : intent.getStringExtra("ipv4");
        String inst = intent == null ? null : intent.getStringExtra("instance");
        if (ip == null || inst == null) {
            stopSelf();
            return START_NOT_STICKY;
        }
        // 前台服务：不常驻的话，切到后台一会儿就会被系统回收
        startForeground(NOTIF_ID, notification(ip));
        if (tun != null) return START_STICKY; // 已经在跑，别重复建

        final String fIp = ip;
        final String fInst = inst;
        new Thread(new Runnable() {
            public void run() {
                establish(fIp, fInst);
            }
        }, "mesh-tun").start();
        return START_STICKY;
    }

    private void establish(String ip, String inst) {
        try {
            Builder b = new Builder();
            b.setSession("雲远程 · 外网通道");
            b.setMtu(1380);
            b.addAddress(ip, 24);
            b.addRoute("10.144.144.0", 24);
            b.addRoute("192.168.0.0", 24);
            tun = b.establish();
            if (tun == null) {
                Mesh.fail(this, "系统没有给出虚拟网卡，检查是否允许了 VPN 请求");
                stopSelf();
                return;
            }
            int rc;
            try {
                rc = EasyTierJNI.setTunFd(inst, tun.getFd());
            } catch (Throwable t) {
                rc = -1;
            }
            if (rc != 0) {
                String e;
                try {
                    e = EasyTierJNI.getLastError();
                } catch (Throwable t) {
                    e = null;
                }
                closeTun();
                Mesh.fail(this, e == null || e.length() == 0 ? "网卡交接失败" : e);
                stopSelf();
                return;
            }
            alive = true;
            sendBroadcast(new Intent(ACTION_STATE));
        } catch (Throwable t) {
            closeTun();
            stopSelf();
        }
    }

    private void closeTun() {
        alive = false;
        try {
            if (tun != null) tun.close();
        } catch (Throwable ignored) {
        }
        tun = null;
    }

    /** 系统撤销或被别的 VPN 抢占时走到这里，把实例一起停掉，别留个空转的内核。 */
    @Override
    public void onRevoke() {
        closeTun();
        Mesh.setOn(this, false);
        new Thread(new Runnable() {
            public void run() {
                try {
                    EasyTierJNI.retainNetworkInstance(null);
                } catch (Throwable ignored) {
                }
            }
        }, "mesh-revoke").start();
        sendBroadcast(new Intent(ACTION_STATE));
        stopSelf();
        super.onRevoke();
    }

    @Override
    public void onDestroy() {
        closeTun();
        sendBroadcast(new Intent(ACTION_STATE));
        super.onDestroy();
    }

    private void createChannel() {
        if (Build.VERSION.SDK_INT < 26) return;
        NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (nm == null) return;
        NotificationChannel ch = new NotificationChannel(CHANNEL, "外网通道", NotificationManager.IMPORTANCE_LOW);
        ch.setDescription("外网通道连接状态");
        ch.setShowBadge(false);
        nm.createNotificationChannel(ch);
    }

    private Notification notification(String ip) {
        Intent open = new Intent(this, MainActivity.class);
        open.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TOP);
        int pf = Build.VERSION.SDK_INT >= 23 ? PendingIntent.FLAG_IMMUTABLE : 0;
        PendingIntent pi = PendingIntent.getActivity(this, 0, open, pf);
        Notification.Builder nb;
        if (Build.VERSION.SDK_INT >= 26) nb = new Notification.Builder(this, CHANNEL);
        else nb = new Notification.Builder(this);
        nb.setContentTitle("外网通道已连接")
                .setContentText(ip + " · 家里电脑的 192.168.0.x 现在可以直接连")
                .setSmallIcon(R.drawable.ic_logo)
                .setOngoing(true)
                .setContentIntent(pi);
        return nb.build();
    }
}
