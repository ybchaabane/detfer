# Short TUI demonstration recorded from a local alpha/gamma environment.
# Recreate with: docs/demo/record.sh

Output docs/demo.gif

Set Shell "bash"
Set FontSize 16
Set Width 1100
Set Height 680
Set Padding 18
Set Framerate 16
Set TypingSpeed 40ms
Set Theme "Catppuccin Mocha"
Set FontFamily "JetBrainsMono Nerd Font"
Set WaitTimeout 20s

Hide
Type "source /tmp/detfer-demo/env.sh && clear"
Enter
Show

Type "detfer tui --executor gamma"
Enter
Wait+Screen /No jobs/
Sleep 1s

Type "n"
Wait+Screen /New transfer/
Sleep 400ms
Type "alpha-work:dataset"
Enter
Type "gamma-project:dataset"
Enter
Down
Down
Space
Down
Down
Down
Down
Type "400k"
Enter
Wait+Screen /Transfer preview/
Sleep 1.5s

Type "s"
Wait+Screen /Submit this transfer/
Sleep 600ms
Type "y"
Wait+Screen /RUNNING/
Sleep 2s
Wait+Screen /%/
Sleep 8s
Wait+Screen /COMPLETED/
Sleep 1.5s

Enter
Wait+Screen /Job details/
Sleep 2.5s
Type "q"
Wait+Screen /detfer jobs/
Sleep 500ms
Type "l"
Wait+Screen /Job logs/
Sleep 2.5s
Type "q"
Wait+Screen /detfer jobs/
Sleep 1s
Type "q"
Sleep 500ms
