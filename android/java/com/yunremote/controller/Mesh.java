package com.yunremote.controller;

import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.VpnService;
import android.os.Build;

import com.easytier.jni.EasyTierJNI;

import org.json.JSONObject;

import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;

/**
 * 外网通道：把组网内核（EasyTier）直接装进 App。
 *
 * <p>手机和家里电脑加入同一个虚拟局域网，电脑的 192.168.0.x 在 4G 下也能直接连，
 * 不需要端口映射、不需要另外装客户端。内核跑在应用进程里，TUN 由 {@link MeshVpnService}
 * 建好后把描述符交给它。
 *
 * <p>这个类只负责三件事：生成配置、拉起/停掉实例、报告状态。真正的收发在原生库里。
 */
public final class Mesh {

    /** 实例名，配置里的 instance_name，也是 setTunFd 用的名字。 */
    public static final String INST = "yunremote";
    /** 与飞牛 NAS 上那套组网同名同密钥，才能互相看见。 */
    public static final String NET_NAME = "yunremote-5aad4ece";
    public static final String NET_SECRET = "2c42ec073deab0b682b177587c1b2ac2";
    /** 公共中转节点；连不上会自己换下一个。 */
    public static final String[] PEERS = {
            "tcp://183.230.36.171:11010",
            "tcp://net.vpspersonxu.xyz:11010",
            "tcp://easytier.weiai.org.cn:11010",
            "tcp://et1.fuis.top:11010",
    };
    /** 家里局域网段，由 NAS 宣告过来。 */
    public static final String LAN_CIDR = "192.168.0.0/24";
    public static final String VNET_CIDR = "10.144.144.0/24";
    /**
     * 通道开着时手机要连的那台电脑。
     *
     * <p>优先打 NAS 那个虚拟网关上的转发口（NAS 把 8899 直通到家里电脑）：
     * 目标落在虚拟网段 10.144.144.0/24 里，TUN 上一定有这条路由，
     * 不依赖「NAS 有没有把 192.168.0.0/24 宣告过来」这一步。
     */
    public static final String TARGET_HOST = "10.144.144.1";
    /** 家里电脑的本地址，虚拟网关这条没通时再试它（走 NAS 的子网代理）。 */
    public static final String FALLBACK_HOST = "192.168.0.60";
    public static final int TARGET_PORT = 8899;
    /** 上一次真正探通的地址，界面与远控页按它拼 URL。 */
    private static volatile String goodHost = null;
    /** 请求系统 VPN 授权的 requestCode。 */
    public static final int REQ_VPN = 1001;

    private static final String PREF = "yunremote";
    private static final String K_ON = "mesh_on";
    private static final String K_IP = "mesh_ip";
    private static final String K_ERR = "mesh_err";

    private Mesh() {
    }

    private static SharedPreferences sp(Context c) {
        return c.getApplicationContext().getSharedPreferences(PREF, Context.MODE_PRIVATE);
    }

    /** 原生库能不能加载；加载不了就说明这台机器的 ABI 没打进包。 */
    public static boolean libReady() {
        try {
            EasyTierJNI.parseConfig("instance_name = \"probe\"\n");
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    public static boolean on(Context c) {
        return sp(c).getBoolean(K_ON, false);
    }

    public static void setOn(Context c, boolean v) {
        sp(c).edit().putBoolean(K_ON, v).apply();
    }

    public static String lastError(Context c) {
        return sp(c).getString(K_ERR, "");
    }

    private static void setError(Context c, String e) {
        sp(c).edit().putString(K_ERR, e == null ? "" : e).apply();
    }

    /** 通道层出错时回报，界面读 lastError 显示。 */
    public static void fail(Context c, String msg) {
        setOn(c, false);
        setError(c, msg);
        try {
            c.sendBroadcast(new Intent(MeshVpnService.ACTION_STATE));
        } catch (Throwable ignored) {
        }
    }

    /** 本机在虚拟网里的地址，按机型算一次就固定下来，免得每次重连换 IP。 */
    public static String ip(Context c) {
        String saved = sp(c).getString(K_IP, null);
        if (saved != null && saved.length() > 0) return saved;
        String seed = Build.MODEL + "|" + Build.ID + "|" + Build.FINGERPRINT;
        int h = seed.hashCode() & 0x7fffffff;
        String ip = "10.144.144." + (100 + (h % 100));
        sp(c).edit().putString(K_IP, ip).apply();
        return ip;
    }

    /** 需要用户点「允许」时返回系统给的那个 Intent，否则返回 null。 */
    public static Intent authIntent(Context c) {
        try {
            return VpnService.prepare(c);
        } catch (Throwable t) {
            return null;
        }
    }

    /** 按当前网络生成 TOML 配置。字段名对齐 EasyTier 2.7 的配置文件格式。 */
    public static String config(Context c, boolean noTun) {
        StringBuilder sb = new StringBuilder(512);
        sb.append("instance_name = \"").append(INST).append("\"\n");
        sb.append("hostname = \"yunremote-phone\"\n");
        sb.append("ipv4 = \"").append(ip(c)).append("\"\n");
        sb.append("\n[network_identity]\n");
        sb.append("network_name = \"").append(NET_NAME).append("\"\n");
        sb.append("network_secret = \"").append(NET_SECRET).append("\"\n");
        for (String p : PEERS) {
            sb.append("\n[[peer]]\nuri = \"").append(p).append("\"\n");
        }
        sb.append("\n[flags]\n");
        sb.append("no_tun = ").append(noTun ? "true" : "false").append("\n");
        sb.append("enable_encryption = true\n");
        sb.append("latency_first = false\n");
        return sb.toString();
    }

    /** 后台起实例，成功后再拉起 VPN 服务接管 TUN。 */
    public static void start(final Context c) {
        final Context app = c.getApplicationContext();
        setError(app, "");
        new Thread(new Runnable() {
            public void run() {
                int rc;
                String err = "";
                try {
                    // 网卡一定由 VpnService 建，内核这边先按 no_tun 起实例，
                    // 等 tun 描述符到了再用 setTunFd 交接。先按有网卡启动只会白失败一次。
                    rc = EasyTierJNI.runNetworkInstance(config(app, true));
                    if (rc != 0) {
                        err = safeError();
                        rc = EasyTierJNI.runNetworkInstance(config(app, false));
                        if (rc != 0) {
                            err = safeError();
                        }
                    }
                } catch (Throwable t) {
                    rc = -1;
                    err = String.valueOf(t.getMessage());
                }
                if (rc != 0) {
                    setOn(app, false);
                    setError(app, err.length() == 0 ? "内核启动失败" : err);
                    notifyChanged(app);
                    return;
                }
                setOn(app, true);
                notifyChanged(app);
                startService(app);
            }
        }, "mesh-start").start();
    }

    private static String safeError() {
        try {
            String e = EasyTierJNI.getLastError();
            return e == null ? "" : e;
        } catch (Throwable t) {
            return "";
        }
    }

    static void startService(Context app) {
        Intent i = new Intent(app, MeshVpnService.class);
        i.putExtra("ipv4", ip(app));
        i.putExtra("instance", INST);
        try {
            if (Build.VERSION.SDK_INT >= 26) app.startForegroundService(i);
            else app.startService(i);
        } catch (Throwable t) {
            setError(app, "拉起通道服务失败：" + t.getMessage());
        }
    }

    /** 断开：先停服务（关 TUN），再停实例。 */
    public static void stop(final Context c) {
        final Context app = c.getApplicationContext();
        try {
            app.stopService(new Intent(app, MeshVpnService.class));
        } catch (Throwable ignored) {
        }
        setOn(app, false);
        notifyChanged(app);
        new Thread(new Runnable() {
            public void run() {
                try {
                    EasyTierJNI.retainNetworkInstance(null);
                } catch (Throwable ignored) {
                }
            }
        }, "mesh-stop").start();
    }

    /**
     * 通道层面的连通自检：直接去敲电脑的 /api/ping。
     *
     * <p>通道开着不等于能到电脑——NAS 那边的子网代理、电脑有没有开机、地址对不对，
     * 都要真的发一个请求才知道。界面拿这个结果显示「电脑已通 / 电脑未通」。
     *
     * @return null 表示通了；否则是一句给人看的原因
     */
    public static String probe() {
        String last = "连不上电脑";
        for (String h : new String[]{TARGET_HOST, FALLBACK_HOST}) {
            last = probeHost(h);
            if (last == null) {
                goodHost = h;
                return null;
            }
        }
        return last;
    }

    /** 实际用哪个地址：探通过就用探通的那个，没探过按虚拟网关。 */
    public static String host() {
        String g = goodHost;
        return (g != null && g.length() > 0) ? g : TARGET_HOST;
    }

    private static String probeHost(String host) {
        HttpURLConnection conn = null;
        try {
            URL u = new URL("http://" + host + ":" + TARGET_PORT + "/api/ping");
            conn = (HttpURLConnection) u.openConnection();
            conn.setConnectTimeout(3000);
            conn.setReadTimeout(3000);
            conn.setRequestProperty("Accept", "application/json");
            int sc = conn.getResponseCode();
            if (sc != 200) return host + " 回了 " + sc;
            InputStream in = conn.getInputStream();
            byte[] buf = new byte[1024];
            int n = in.read(buf);
            in.close();
            if (n <= 0) return "电脑没回内容";
            String body = new String(buf, 0, n, "UTF-8");
            if (body.contains("yunremote") || body.contains("kind")) return null;
            return host + " 端口上不是雲远程";
        } catch (Throwable t) {
            String m = String.valueOf(t.getMessage());
            String low = m.toLowerCase();
            if (low.contains("timed out") || low.contains("timeout")) {
                return "到 " + host + " 超时（电脑没开机，或通道还没通）";
            }
            if (low.contains("refused")) {
                return host + " 拒绝连接（电脑端软件没运行）";
            }
            if (low.contains("unreachable") || low.contains("no route")) {
                return "通道还没把家里的网段带过来";
            }
            return m.length() == 0 ? "连不上电脑" : m;
        } finally {
            if (conn != null) conn.disconnect();
        }
    }

    /** 给界面显示的目标地址。 */
    public static String target() {
        return host() + ":" + TARGET_PORT;
    }

    /**
     * 从内核读一次运行状态。
     *
     * @return 形如 {@code {"running":true,"ip":"10.144.144.120","peers":2}}，读不到时 running=false。
     */
    public static JSONObject status() {
        JSONObject out = new JSONObject();
        try {
            String json = EasyTierJNI.collectNetworkInfos(8);
            if (json == null) {
                out.put("running", false);
                return out;
            }
            JSONObject root = new JSONObject(json);
            JSONObject map = root.optJSONObject("map");
            if (map == null) map = root;
            JSONObject info = map.optJSONObject(INST);
            if (info == null) {
                out.put("running", false);
                return out;
            }
            out.put("running", info.optBoolean("running", false));
            JSONObject node = info.optJSONObject("my_node_info");
            if (node != null) {
                JSONObject v4 = node.optJSONObject("virtual_ipv4");
                if (v4 != null) {
                    JSONObject addr = v4.optJSONObject("address");
                    if (addr != null) {
                        long a = addr.optLong("addr", 0);
                        if (a != 0) {
                            out.put("ip", ((a >> 24) & 0xFF) + "." + ((a >> 16) & 0xFF) + "."
                                    + ((a >> 8) & 0xFF) + "." + (a & 0xFF));
                        }
                    }
                }
            }
            String em = info.optString("error_msg", "");
            if (em.length() > 0) out.put("error", em);
            return out;
        } catch (Throwable t) {
            try {
                out.put("running", false);
            } catch (Exception ignored) {
            }
            return out;
        }
    }

    /** 状态变了通知界面刷新，用广播，不持有 Activity。 */
    private static void notifyChanged(Context c) {
        try {
            c.sendBroadcast(new Intent(MeshVpnService.ACTION_STATE));
        } catch (Throwable ignored) {
        }
    }
}
