using System;
using System.IO;
using System.Text;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;

namespace LaSync;

/// Shows the end of the core's log inside LaSync, so it works even where Notepad does not.
public sealed class LogWindow : Window
{
    private const int TailBytes = 256 * 1024;
    private readonly string _path;
    private readonly TextBox _text = new()
    {
        IsReadOnly = true,
        FontFamily = new FontFamily("Cascadia Mono, Consolas"),
        FontSize = 12,
        TextWrapping = TextWrapping.NoWrap,
        HorizontalScrollBarVisibility = ScrollBarVisibility.Auto,
        VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
    };

    public LogWindow(string path)
    {
        _path = path;
        Title = "LaSync log";
        Width = 900;
        Height = 560;
        WindowStartupLocation = WindowStartupLocation.CenterOwner;
        System.Windows.Automation.AutomationProperties.SetName(_text, "Log");
        Content = Layout();
        Reload();
        // ScrollToEnd before the first layout does nothing: scroll again once shown
        ContentRendered += (_, _) => _text.ScrollToEnd();
    }

    private DockPanel Layout()
    {
        var refresh = new Button { Content = "Reload", Margin = new Thickness(0, 0, 8, 0) };
        refresh.Click += (_, _) => Reload();
        var copy = new Button { Content = "Copy all", Margin = new Thickness(0, 0, 8, 0) };
        copy.Click += (_, _) => Clipboard.SetText(_text.Text);
        var folder = new Button { Content = "Open folder" };
        folder.Click += (_, _) => App.Reveal(_path);
        var bar = new StackPanel { Orientation = Orientation.Horizontal, Margin = new Thickness(0, 0, 0, 10) };
        bar.Children.Add(refresh);
        bar.Children.Add(copy);
        bar.Children.Add(folder);
        var root = new DockPanel { Margin = new Thickness(16) };
        DockPanel.SetDock(bar, Dock.Top);
        root.Children.Add(bar);
        root.Children.Add(_text);
        return root;
    }

    private void Reload()
    {
        _text.Text = ReadTail(_path);
        _text.ScrollToEnd();
    }

    /// The last TailBytes of the file, read while the core keeps writing to it.
    private static string ReadTail(string path)
    {
        if (!File.Exists(path)) return "No log yet: the core was started outside LaSync (e.g. from a terminal), so its output is there.";
        using var fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete);
        var start = Math.Max(0, fs.Length - TailBytes);
        fs.Seek(start, SeekOrigin.Begin);
        using var reader = new StreamReader(fs, Encoding.UTF8);
        var text = reader.ReadToEnd();
        if (start > 0) text = text[(text.IndexOf('\n') + 1)..]; // drop the cut first line
        return text.Length > 0 ? text : "The log is empty.";
    }
}
