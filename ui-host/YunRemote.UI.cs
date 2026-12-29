// 雲远程 桌面外壳（原生窗口 + WebView2）
//
// 为什么不用「浏览器 --app 模式」：那样任务栏、进程名、Alt-Tab 里都是 Edge，
// 用户一眼就看出来是网页。这里用 Win32 窗体 + WebView2 承载同一套界面，
// 窗口标题、图标、任务栏项都是「雲远程」自己，关窗缩到托盘，进程继续在后台跑。
//
// 编译：tools\build_ui.py（csc.exe，C# 5 语法，别用字符串插值 / ?. / => 表达式成员）
using System;
using System.Drawing;
using System.IO;
using System.Net;
using System.Runtime.InteropServices;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

static class Win32
{
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    public static extern IntPtr FindWindow(string cls, string title);

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    public static extern IntPtr FindWindowEx(IntPtr parent, IntPtr child, string cls, string title);

    [DllImport("user32.dll")]
    public static extern bool PostMessage(IntPtr h, uint msg, IntPtr w, IntPtr l);

    [DllImport("user32.dll")]
    public static extern bool SetForegroundWindow(IntPtr h);

    [DllImport("user32.dll")]
    public static extern bool ShowWindow(IntPtr h, int cmd);

    [DllImport("user32.dll")]
    public static extern bool ReleaseCapture();

    [DllImport("user32.dll")]
    public static extern IntPtr SendMessage(IntPtr h, uint msg, IntPtr w, IntPtr l);

    // 标题栏跟随系统深浅色：Win10 2004+ / Win11 用 20，早期预览版是 19
    [DllImport("dwmapi.dll")]
    public static extern int DwmSetWindowAttribute(IntPtr hwnd, int attr, ref int value, int size);
}

static class Theme
{
    // 深色下窗口对接色；浅色沿用原来的灰白
    public const int DarkArgb = 0x0B0D11;
    public const int LightArgb = 0xF2F3F7;

    /// <summary>系统「应用」是深色吗。读注册表，比 WinRT 的 UISettings 稳，也不用等 COM。</summary>
    public static bool IsDark()
    {
        try
        {
            using (Microsoft.Win32.RegistryKey k = Microsoft.Win32.Registry.CurrentUser.OpenSubKey(
                @"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize"))
            {
                if (k == null) return false;
                object v = k.GetValue("AppsUseLightTheme");
                if (v == null) return false;
                return Convert.ToInt32(v) == 0;
            }
        }
        catch { return false; }
    }

    public static Color Back(bool dark)
    {
        return dark ? Color.FromArgb(11, 13, 17) : Color.FromArgb(242, 243, 247);
    }

    /// <summary>把窗口标题栏刷成深/浅，失败就静默（旧系统没有这个属性）。</summary>
    public static void ApplyTitleBar(IntPtr hwnd, bool dark)
    {
        if (hwnd == IntPtr.Zero) return;
        int v = dark ? 1 : 0;
        try { Win32.DwmSetWindowAttribute(hwnd, 20, ref v, sizeof(int)); } catch { }
        try { Win32.DwmSetWindowAttribute(hwnd, 19, ref v, sizeof(int)); } catch { }
    }
}

static class Program
{
    public const string AppTitle = "雲远程";
    public const uint WM_SHOWME = 0x8000 + 1;

    static Mutex mutex;

    /// <summary>外壳自己的日志：崩溃/加载失败要留证据，不能一声不响就消失。</summary>
    public static void Log(string msg)
    {
        try
        {
            string dir = Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                "YunRemote", "logs");
            Directory.CreateDirectory(dir);
            File.AppendAllText(Path.Combine(dir, "ui.log"),
                DateTime.Now.ToString("HH:mm:ss") + " " + msg + Environment.NewLine);
        }
        catch { }
    }

    [STAThread]
    static void Main(string[] args)
    {
        string url = "http://127.0.0.1:8899/";
        for (int i = 0; i < args.Length; i++)
        {
            if (args[i] == "--url" && i + 1 < args.Length) url = args[i + 1];
        }

        bool created;
        mutex = new Mutex(true, "Global\\YunRemote.UI.SingleInstance", out created);
        if (!created)
        {
            // 已经有一个窗口：把它叫到前台，自己不重复开
            IntPtr h = Win32.FindWindow(null, AppTitle);
            if (h != IntPtr.Zero)
            {
                Win32.ShowWindow(h, 9); // SW_RESTORE
                Win32.PostMessage(h, WM_SHOWME, IntPtr.Zero, IntPtr.Zero);
                Win32.SetForegroundWindow(h);
            }
            return;
        }

        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        try
        {
            Application.Run(new MainForm(url));
        }
        catch (Exception ex)
        {
            Log("外壳崩溃：" + ex);
        }
    }
}

class MainForm : Form
{
    readonly string startUrl;
    WebView2 web;
    NotifyIcon tray;
    bool reallyQuit;
    bool darkMode;
    bool revealed; // 页面第一次画好了才把窗口亮出来，别让人先看一块黑板
    System.Windows.Forms.Timer revealTimer;

    const uint WM_SETTINGCHANGE = 0x001A;
    const uint WM_THEMECHANGED = 0x031A;

    // 窗口和托盘图标：先找 exe 同目录的 icon.ico（安装包会放一份在 ui\ 下），
    // 再退到编进 exe 资源里的那个。ExtractAssociatedIcon 在部分机器上会返回
    // 一个白底图片占位图，任务栏上就变成一个「图片」模样，所以优先读文件。
    static Icon LoadAppIcon()
    {
        try
        {
            string dir = AppDomain.CurrentDomain.BaseDirectory;
            string[] cands = new string[] {
                Path.Combine(dir, "icon.ico"),
                Path.Combine(dir, "..", "assets", "icon.ico"),
                Path.Combine(dir, "..", "icon.ico"),
            };
            foreach (string p in cands)
            {
                if (File.Exists(p)) return new Icon(p);
            }
        }
        catch { }
        try { return Icon.ExtractAssociatedIcon(Application.ExecutablePath); }
        catch { return SystemIcons.Application; }
    }

    public MainForm(string url)
    {
        startUrl = url;
        Text = Program.AppTitle;
        Width = 1180;
        Height = 800;
        MinimumSize = new Size(920, 640);
        StartPosition = FormStartPosition.CenterScreen;
        darkMode = Theme.IsDark();
        BackColor = Theme.Back(darkMode);
        Icon = LoadAppIcon();

        web = new WebView2();
        web.Dock = DockStyle.Fill;
        Controls.Add(web);

        // 先隐身：WebView2 刚开始是一块空底，直接显示会先闪一下黑窗，再出界面。
        // 等页面首次渲染完成（NavigationCompleted）再亮窗口。兜底 4 秒后无论如何都亮。
        Opacity = 0;
        ShowInTaskbar = false;
        revealTimer = new System.Windows.Forms.Timer();
        revealTimer.Interval = 4000;
        revealTimer.Tick += delegate { Reveal(); };
        revealTimer.Start();

        Load += OnLoaded;
        FormClosing += OnClosing;
        HandleCreated += delegate { Theme.ApplyTitleBar(Handle, darkMode); };

        BuildTray();
    }

    /// <summary>页面画好了：窗口现真身（只做一次）。</summary>
    void Reveal()
    {
        if (revealed) return;
        revealed = true;
        if (revealTimer != null) { revealTimer.Stop(); revealTimer = null; }
        try
        {
            Opacity = 1;
            ShowInTaskbar = true;
            if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
            Show();
            Activate();
        }
        catch { }
    }

    /// <summary>系统切换深浅色时重新刷标题栏与窗口底色，不用重启程序。</summary>
    void SyncTheme()
    {
        bool dark = Theme.IsDark();
        if (dark == darkMode) return;
        darkMode = dark;
        Theme.ApplyTitleBar(Handle, dark);
        BackColor = Theme.Back(dark);
        if (web != null) web.DefaultBackgroundColor = Theme.Back(dark);
    }

    void BuildTray()
    {
        tray = new NotifyIcon();
        tray.Icon = Icon;
        tray.Text = Program.AppTitle;
        tray.Visible = true;
        ContextMenuStrip menu = new ContextMenuStrip();
        menu.Items.Add("显示主界面", null, delegate { ShowFromTray(); });
        menu.Items.Add(new ToolStripSeparator());
        menu.Items.Add("退出程序", null, delegate { QuitAll(); });
        tray.ContextMenuStrip = menu;
        tray.DoubleClick += delegate { ShowFromTray(); };
    }

    async void OnLoaded(object sender, EventArgs e)
    {
        // 万一被父进程用 SW_HIDE 拉起来（STARTF_USESHOWWINDOW），这里强行亮出来
        BeginInvoke((Action)delegate
        {
            Show();
            if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
            Win32.SetForegroundWindow(Handle);
        });

        try
        {
            string dataDir = Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                "YunRemote", "WebView2");
            Directory.CreateDirectory(dataDir);
            CoreWebView2Environment env = await CoreWebView2Environment.CreateAsync(null, dataDir);
            await web.EnsureCoreWebView2Async(env);

            CoreWebView2Settings st = web.CoreWebView2.Settings;
            st.AreDefaultContextMenusEnabled = false;
            st.IsStatusBarEnabled = false;
            st.AreDevToolsEnabled = false;
            st.IsZoomControlEnabled = false;
            st.IsPasswordAutosaveEnabled = false;
            st.IsGeneralAutofillEnabled = false;
            web.DefaultBackgroundColor = Theme.Back(darkMode);

            // 站内不开新窗口：外链一律用系统浏览器打开
            web.CoreWebView2.NewWindowRequested += delegate(object s2, CoreWebView2NewWindowRequestedEventArgs a)
            {
                a.Handled = true;
                try { System.Diagnostics.Process.Start(a.Uri); }
                catch { }
            };

            // 页面首帧画完再把窗口亮出来（之前 Opacity=0，看不见那块空底）
            web.CoreWebView2.NavigationCompleted += delegate(object s3, CoreWebView2NavigationCompletedEventArgs a3)
            {
                try { BeginInvoke((Action)delegate { Reveal(); }); } catch { }
            };

            // 带个时间戳，免得 WebView2 拿缓存里的旧界面糊弄人（#锚点要留在最后）
            int hi = startUrl.IndexOf('#');
            string head = hi >= 0 ? startUrl.Substring(0, hi) : startUrl;
            string frag = hi >= 0 ? startUrl.Substring(hi) : "";
            string bust = head + (head.IndexOf('?') >= 0 ? "&" : "?")
                + "_t=" + DateTime.Now.Ticks.ToString() + frag;
            web.CoreWebView2.Navigate(bust);
        }
        catch (Exception ex)
        {
            Reveal();
            MessageBox.Show("界面组件（WebView2）没能启动：\n" + ex.Message +
                "\n\n请确认系统里有 Microsoft Edge WebView2 运行时（Win10/11 一般自带）。",
                Program.AppTitle, MessageBoxButtons.OK, MessageBoxIcon.Warning);
        }
    }

    protected override void WndProc(ref Message m)
    {
        if (m.Msg == (int)Program.WM_SHOWME)
        {
            ShowFromTray();
            return;
        }
        // 系统主题变了（设置里切深浅色），标题栏要跟上，别一半深一半浅
        if (m.Msg == (int)WM_SETTINGCHANGE || m.Msg == (int)WM_THEMECHANGED)
        {
            base.WndProc(ref m);
            try { SyncTheme(); } catch { }
            return;
        }
        base.WndProc(ref m);
    }

    void ShowFromTray()
    {
        Show();
        if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
        Activate();
        Win32.SetForegroundWindow(Handle);
    }

    void OnClosing(object sender, FormClosingEventArgs e)
    {
        if (e.CloseReason == CloseReason.UserClosing && !reallyQuit)
        {
            // 关窗不是退出：收到托盘，后台服务照跑
            e.Cancel = true;
            Hide();
            tray.ShowBalloonTip(2500, "雲远程 仍在运行",
                "窗口收到托盘了。双击托盘图标可以再打开，右键可以彻底退出。",
                ToolTipIcon.Info);
        }
    }

    void QuitAll()
    {
        reallyQuit = true;
        try
        {
            // 顺手把后台服务一起停掉，别留幽灵进程
            WebRequest req = WebRequest.Create("http://127.0.0.1:8899/api/quit");
            req.Method = "POST";
            req.Timeout = 2000;
            using (WebResponse resp = req.GetResponse()) { }
        }
        catch { }
        if (tray != null) tray.Visible = false;
        Application.Exit();
    }
}
