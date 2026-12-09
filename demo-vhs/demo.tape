Output cadr-demo.gif

Set Shell "zsh"
Set FontSize 16
Set FontFamily "Monaspace Neon"
Set Width 1400
Set Height 850
Set Padding 30
Set Theme "Jellybeans"
Set TypingSpeed 60ms

Hide
  # Prepare directory
  Type "cd /Users/abee/code/tests/cadr-test-app" Enter
  Sleep 0.5

Show
Sleep 0.8
Type "cadr run --tui" 
Sleep 1
Enter

# --- INTERACTION ---
# Watch heatmap/rolling functions
Sleep 3

# Navigate
Type "0"
Sleep 0.8
# go inside latest function called
Enter
Sleep 1

# show the function
Type "j"
Sleep 0.35
Type "j"
Sleep 0.35
Type "j"
Sleep 0.35

Type "k"
Sleep 0.35
Type "k"
Sleep 0.35
Type "k"
Sleep 0.35

# highlight function in neovim
Type "V"
Sleep 1.2
Escape
Sleep 0.3

# Exit Editor (nvim)
Type ":q" Enter
Sleep 1
Type "m"
Sleep 1.6


# Resume
# open endpoints and hit /books
Type "2"
Sleep 0.8

Type "j"
Sleep 0.3
Type "j"
Sleep 0.3
Type "j"
Sleep 0.3

Type "k"
Sleep 0.3
Type "k"
Sleep 0.3
Type "k"
Sleep 0.3

Ctrl+S
Sleep 1.5
Type "0"
Sleep 0.8
Enter
Sleep 1

Type "j"
Sleep 0.3
Type "j"
Sleep 0.3
Type "j"
Sleep 0.3
Type "j"
Sleep 0.3
Type "V"
Sleep 1
Escape
Sleep 0.3
Type ":q" Enter
Sleep 1

# back to tui and show mark difference.
Type "1"
Sleep 0.8
Type "0"
Sleep 0.8
Type "["
Sleep 1.6
Type "j"
Sleep 0.4
Enter
Sleep 1
Type "V"
Sleep 1
Escape
Sleep 0.3
Type ":q" Enter
Sleep 1

# query 1 book
Type "2"
Sleep 0.8
Type "j"
Sleep 0.3
Type "j"
Sleep 0.3
Type "j"
Sleep 0.3
Enter
Sleep 0.8
Enter
Sleep 0.4
Backspace
Sleep 0.3
Type "1"
Sleep 0.3
Ctrl+S
Sleep 1.5
Escape
Sleep 0.4

# Show functions again, then logs
Type "1"
Sleep 0.8
Type "0"
Sleep 0.8
Type "G"
Sleep 1
Type "3"
Sleep 1.2


# cleanup
Type "q"
Sleep 0.4
Ctrl+C
