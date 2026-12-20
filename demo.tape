# Records docs/demo.gif, the picture in the README.
#
#   go build -o bounatsa . && vhs demo.tape
#
# It runs bounatsa --demo: a scripted, offline world in which every address
# is from a range reserved for documentation. The sleeps below follow that
# script (internal/demo): an incident at 7s, a new IP at 15s, an outage
# from 24s to 34s.

Output docs/demo.gif

Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 700
Set Padding 16
Set Framerate 20
Set Theme "Catppuccin Mocha"
Set TypingSpeed 60ms

Hide
Type "./bounatsa --demo" Enter
Sleep 1.5s
Show

# A dead-calm sea.
Sleep 4s

# Cloudflare reports an incident: open it.
Sleep 5s
Tab
Sleep 400ms
Down
Sleep 800ms
Enter
Sleep 4s
Escape

# The public IP changes.
Sleep 4.5s

# Add a check.
Type "a"
Sleep 1s
Enter
Sleep 400ms
Type "https://shop.example.com"
Enter
Sleep 400ms
Type "Shop"
Enter
Sleep 400ms
Enter
Sleep 400ms
Enter
Sleep 400ms
Enter

# Meanwhile the database has gone down: find it and look closer.
Sleep 3s
Type "/"
Sleep 400ms
Type "data"
Sleep 800ms
Enter
Sleep 500ms
Enter
Sleep 4s
Escape
Sleep 400ms
Escape

# It comes back.
Sleep 3s
Type "?"
Sleep 3s
Escape
Sleep 1s

Hide
Type "q"
