package bus

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// DesktopNotify es desktopNotify para otros paquetes (el runner avisa de mensajes retenidos).
func DesktopNotify(title, body string) { desktopNotify(title, body) }

// desktopNotify muestra una notificación del sistema, sin esperar ni fallar.
// Sirve para los agentes que no se pueden despertar solos (un IDE parado):
// la persona ve que tiene un mensaje y se lo dice. AGENTBUS_NO_DESKTOP=1 la
// desactiva.
func desktopNotify(title, body string) {
	if os.Getenv("AGENTBUS_NO_DESKTOP") != "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		if _, err := exec.LookPath("notify-send"); err != nil {
			return
		}
		cmd = exec.Command("notify-send", "--app-name=agentbus", title, body)
	case "darwin":
		q := func(s string) string { return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"` }
		cmd = exec.Command("osascript", "-e", "display notification "+q(body)+" with title "+q(title))
	case "windows":
		q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
		script := `[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null;` +
			`$t = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02);` +
			`$x = $t.GetElementsByTagName('text'); $x.Item(0).AppendChild($t.CreateTextNode(` + q(title) + `)) > $null;` +
			`$x.Item(1).AppendChild($t.CreateTextNode(` + q(body) + `)) > $null;` +
			`[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show([Windows.UI.Notifications.ToastNotification]::new($t))`
		cmd = exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	default:
		return
	}
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}
