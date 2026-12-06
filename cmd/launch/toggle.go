package main

import "magicos/internal/menuwin"

// Окно лаунчера — общее окно-меню MagicOS (internal/menuwin): обычное
// плавающее kitty-окно (правило sway в 50-magicos-terminal.conf), его
// держит скрытым в scratchpad служба magicos-launch, win+d показывает и
// прячет его через sway.
var menu = menuwin.Window{Unit: "magicos-launch.service", AppID: "magicos-launch"}
