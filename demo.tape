# Records assets/demo.gif:  vhs demo.tape
# Needs burrow on PATH and python3 for the sample app.

Output assets/demo.gif
Require burrow
Require python3

Set Shell bash
Set FontSize 16
Set Width 1200
Set Height 700
Set Padding 16
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Hide
Type "export XDG_STATE_HOME=$(mktemp -d) XDG_CONFIG_HOME=$(mktemp -d)" Enter
Type "burrow server --domain burrow.localhost --token demo >/dev/null 2>&1 &" Enter
Type "python3 -m http.server 3000 >/dev/null 2>&1 &" Enter
Type "U=http://demo.burrow.localhost:8080" Enter
Type "(sleep 3; curl -s $U/ >/dev/null; sleep 1; curl -s -XPOST -H 'Content-Type: application/json' -d '{\"user\":\"nick\",\"plan\":\"pro\"}' $U/api/signup >/dev/null; sleep 1; curl -s $U/missing >/dev/null) &" Enter
Type "clear" Enter
Show

Type "burrow http 3000 --server http://burrow.localhost:8080 --token demo --subdomain demo"
Sleep 500ms
Enter
Sleep 6s

# open the POST and look at both tabs
Type "j"
Sleep 600ms
Enter
Sleep 2s
Tab
Sleep 2s
Escape
Sleep 800ms

# replay it
Type "r"
Sleep 2s

# filter to errors
Type "/"
Sleep 400ms
Type "4xx"
Enter
Sleep 2s
Type "/"
Escape
Sleep 1s

Type "q"
Sleep 500ms
Hide
Type "kill %1 %2" Enter
