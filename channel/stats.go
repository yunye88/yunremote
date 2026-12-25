package channel

import (
	"fmt"
	"time"
)

// Link 一条可用的通道：UDP 直连或 TCP 中继都满足它。
type Link interface {
	// Ping 发一个探测包并等回包，返回往返时间。
	Ping(seq uint32, timeout time.Duration) (time.Duration, error)
	// Kind 返回通道类型，用于报告里区分直连/中继。
	Kind() string
	Close() error
}

// Stats 一次延迟探测的统计结果。
type Stats struct {
	Kind   string
	Sent   int
	Recv   int
	Lost   int
	Min    time.Duration
	Avg    time.Duration
	Max    time.Duration
	Jitter time.Duration
}

// LossPercent 丢包率（%）。
func (s Stats) LossPercent() float64 {
	if s.Sent == 0 {
		return 0
	}
	return float64(s.Lost) / float64(s.Sent) * 100
}

// Grade 给线路一个中文评价，判断标准按远程桌面手感定的：
// 直连 40ms 以内、中继 80ms 以内都算「优秀」，超过 200ms 或丢包 5% 以上就算「差」。
func (s Stats) Grade() string {
	loss := s.LossPercent()
	switch {
	case loss >= 5:
		return "差（丢包太多，操作会明显卡顿）"
	case s.Recv == 0:
		return "差（一个回包都没收到）"
	case loss >= 1:
		return "一般（有零星丢包）"
	case s.Avg <= 40*time.Millisecond:
		return "优秀（操作跟手）"
	case s.Avg <= 80*time.Millisecond:
		return "良好"
	case s.Avg <= 200*time.Millisecond:
		return "一般（能看清，拖拽略顿）"
	default:
		return "差（延迟过高）"
	}
}

// String 输出中文报告，直接打到控制台。
func (s Stats) String() string {
	kindName := "UDP 直连"
	if s.Kind == "tcp-relay" {
		kindName = "TCP 中继"
	}
	return fmt.Sprintf(`通道类型    %s
探测包数    %d 发 / %d 收 / %d 丢（丢包 %.1f%%）
延迟       最小 %s ／ 平均 %s ／ 最大 %s
抖动        %s
评价        %s`,
		kindName, s.Sent, s.Recv, s.Lost, s.LossPercent(),
		fmtDur(s.Min), fmtDur(s.Avg), fmtDur(s.Max), fmtDur(s.Jitter), s.Grade())
}

// fmtDur 打印时长。Windows 的时钟粒度约 0.5ms，本机回环常常测出 0，
// 这时候直接写 0s 会让人误以为没测到，统一显示为「<1ms」。
func fmtDur(d time.Duration) string {
	if d < time.Millisecond {
		return "<1ms"
	}
	return d.Round(time.Microsecond).String()
}

func round(d time.Duration) time.Duration {
	if d == 0 {
		return 0
	}
	// 微秒精度：本机回环常常只有几十微秒，四舍五入到毫秒会全变成 0
	return d.Round(time.Microsecond)
}

// Measure 在一条通道上打 count 个探测包，间隔 interval，单包超时 timeout。
func Measure(link Link, count int, interval, timeout time.Duration) Stats {
	if count <= 0 {
		count = 60
	}
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	st := Stats{Kind: link.Kind(), Sent: count}
	var sum time.Duration
	var last time.Duration
	var jitterSum time.Duration
	for i := 0; i < count; i++ {
		rtt, err := link.Ping(uint32(i+1), timeout)
		if err != nil {
			st.Lost++
		} else {
			st.Recv++
			sum += rtt
			if st.Min == 0 || rtt < st.Min {
				st.Min = rtt
			}
			if rtt > st.Max {
				st.Max = rtt
			}
			if last > 0 {
				d := rtt - last
				if d < 0 {
					d = -d
				}
				jitterSum += d
			}
			last = rtt
		}
		if i < count-1 {
			time.Sleep(interval)
		}
	}
	if st.Recv > 0 {
		st.Avg = sum / time.Duration(st.Recv)
		if st.Recv > 1 {
			st.Jitter = jitterSum / time.Duration(st.Recv-1)
		}
	}
	return st
}
