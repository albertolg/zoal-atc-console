# ZOAL ATC console: install on your computer

The console is the air traffic control side of ZOAL ATC. This package runs it on your own Mac, Windows or Linux computer, with your own ChatGPT or GitHub Copilot plan to understand what you say, or with no AI at all if you call by button. You do not need Docker, Redis, a server or an API key.

> This is a hobby project, not approved ATC software. Never use it for real flying or as a training reference.

## What you need

| | |
| --- | --- |
| **Computer** | One of these: a Mac with Apple Silicon (M1 or newer) and macOS 12 or newer; a 64-bit Intel or AMD PC with Windows 11, or Windows 10 version 1809 or newer; a 64-bit Intel or AMD PC with Linux |
| **Free memory** | About 3 GB for the console, on top of X-Plane |
| **Free disk** | About 3 GB while you install, 2 GB after |
| **X-Plane** | 12.4.4 or newer, on this computer |
| **Navigraph** | Optional. A subscription with navigation data makes the controllers more accurate (step 2) |
| **ZOAL ATC plugin** | Installed and working. Follow the [quick start](https://x-z7a.github.io/zoal-atc/) first |
| **SimBrief** | A free account, with its Pilot ID saved in the plugin |
| **AI model** | Optional, for speaking and typing to ATC. A ChatGPT plan that includes Codex, or a GitHub Copilot plan (step 1) |

The download, `zoal-atc-console.zip`, is the same for all three systems.

**What leaves your computer.** With Codex or Copilot, the words of each call you speak or type go to OpenAI or GitHub through your login, with details of your flight such as your callsign and route. With buttons only, or your own Ollama, they do not. Your voice does not leave the computer: the plugin turns it into text first. The console also contacts SimBrief for your flight plan and X-Plane's weather service.

**Commands** in this guide are typed into a terminal:

- **Mac:** press ⌘ Space, type `Terminal`, press Return.
- **Windows:** open the Start menu, type `PowerShell`, press Enter. Use PowerShell, not Command Prompt.
- **Linux:** open your usual terminal.

## 1. Choose how you talk to ATC

**The AI model is optional.** The console uses one for a single job: understanding calls in your own words. The controllers' decisions, clearances and traffic do not need it.

| | With an AI model | Without one |
| --- | --- | --- |
| **Calls by button**, readbacks included | Yes | Yes |
| **Speaking** with push-to-talk | Yes | No |
| **Typing** a call in your own words | Yes | No |
| **Unusual questions**, such as the weather at another airport | Yes | Only where there is a button for it |
| **An account** | ChatGPT or GitHub Copilot, or your own Ollama | None |

**To fly with buttons only**, skip the rest of this step. In step 4, also change the `llm_url` line in `config.yaml` to `llm_url: none`. You can add a model later.

### It uses the subscription you already have

The console does not ask for an API key, which is billed for every call. It asks through a program you log in to with your own account, so your calls come out of a plan you already pay for. The `llm_provider` setting says which:

| Setting | Program | Account | What your calls count toward |
| --- | --- | --- | --- |
| `codex` (already set) | OpenAI's Codex CLI | A ChatGPT plan that includes Codex | Your plan's Codex limits, which can be per five hours and per week |
| `copilot` | GitHub's Copilot CLI | A GitHub Copilot plan | Your plan's monthly Copilot allowance |
| `ollama` | [Ollama](https://ollama.com), on your own hardware | None | Nothing, but it needs a powerful graphics card or a Mac with a lot of memory |

**It does count toward those limits.** They are the same ones your other Codex or Copilot work uses, so a long flight leaves you less for that, and a busy week of coding leaves you less to fly with. When you reach a limit, ATC answers spoken and typed calls with "say again" until it resets. Buttons keep working, and they do not use your allowance. If you have bought extra credits or allowed extra spending with OpenAI or GitHub, calls past the limit may use those.

You need only one of these programs.

### Codex

On a **Mac or Linux**, run:

```sh
curl -fsSL https://chatgpt.com/codex/install.sh | sh
```

On **Windows**, run:

```powershell
powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"
```

Close the terminal and open it again, so that it finds the new program. Then log in. Your browser opens; sign in with your **ChatGPT account**. Do not use an API key, which is billed separately from your plan.

```sh
codex login
```

Check it:

```sh
codex login status
```

It should say `Logged in using ChatGPT`.

Already have Codex? Update it. This console was tested with version 0.171.0, and an older one may not start. `codex --version` shows yours.

### GitHub Copilot instead

It needs macOS 14 or newer on a Mac. On a **Mac or Linux**, run:

```sh
curl -fsSL https://gh.io/copilot-install | bash
```

On **Windows**, run:

```powershell
winget install GitHub.Copilot
```

Close the terminal and open it again, then log in with your GitHub account:

```sh
copilot login
```

In step 4, also change the `llm_provider` line in `config.yaml` to `llm_provider: copilot`.

## 2. Update the navigation data (recommended)

The controllers read airports, controllers, airspace and procedures from your X-Plane folder. X-Plane comes with all of these, so **the console works without this step**. X-Plane's own navigation data is old, though, and some of it is missing. [Navigraph](https://navigraph.com) sells current data, and the console uses it where it finds it.

**This is not included in the download, and you may not share yours.** You need your own Navigraph subscription that includes navigation data for X-Plane.

### What you get

| | X-Plane's own data | With Navigraph |
| --- | --- | --- |
| **Departures, arrivals and approaches** | From the cycle X-Plane shipped with, 2406 (June 2024) in the version we tested. A newer one in your flight plan may be unknown to the controller, or have changed since | The current ones, and approaches at more airports |
| **Waypoints and airways** | From that same old cycle. A new waypoint in your route is unknown | Current |
| **Controllers and their airspace** | Tower, approach and centre, as X-Plane ships them | Current |
| **Airport frequencies** | Only those in the airport's scenery. Some airports have a tower there and no ground controller | Missing ones are added, over 5,000 worldwide |
| **What controllers are called** | Names worked out from the scenery and the city | The names used on the radio, such as "Kennedy Tower" |
| **Centre sectors** | Each centre is mostly one controller | A large centre is split, and hands you from one frequency to the next |
| **Headings** | Worked out from runway numbers, so a few degrees off | Uses the published magnetic variation |
| **Approaches that are not straight in** | Vectored to the runway's own line | Vectored to the published approach course |

If you fly without it, keep the old data in mind when you file. If SimBrief gives you a departure or arrival the controller does not know, choose another one, or ask for "no SID".

### What to install

The console uses two entries from Navigraph. Install both.

| Entry | What the console reads from it |
| --- | --- |
| **X-Plane 12** | Procedures, waypoints, airways, holds, controllers and airspace. X-Plane itself uses it too |
| **Little NavMap** | One database with the extra frequencies, radio names, centre sectors, magnetic variation and approach courses. You do not need the Little Navmap program |

### On a Mac or Windows: FMS Data Manager

1. Close X-Plane.
2. Download **FMS Data Manager** from [Navigraph's downloads page](https://navigraph.com/downloads). Navigraph Hub is a different program and does not install these. Open it and sign in.
3. Open **Addon Mappings** and look for **X-Plane 12**. If it is not there, or points to the wrong place, remove it, press **+ Add** and choose **X-Plane 12**. Under **Install into**, choose **User Defined Folder**, and select the `Custom Data` folder inside your X-Plane 12 folder.
4. Press **+ Add** again and choose **Little NavMap**. Choose **User Defined Folder** again, and select the **same `Custom Data` folder**. If you also use the Little Navmap program, keep its own entry as well.
5. Press **Save**.
6. In the **Addon List**, select both and press **Update**.

### On Linux: by hand

FMS Data Manager does not run on Linux. From [Navigraph's downloads page](https://navigraph.com/downloads), find the manual downloads, and get the Linux files for **X-Plane 12** and **Little Navmap**.

1. Close X-Plane.
2. Unzip the X-Plane 12 file. Copy what is inside its folder, not the folder itself, into `Custom Data` in your X-Plane 12 folder. Keep the subfolders as they are.
3. In `Custom Data`, make a folder named `little_navmap_db`. Put `little_navmap_navigraph.sqlite` from the other file in it.

### Check it

Your X-Plane 12 folder should now have these, among others:

```text
Custom Data/cycle_info.txt
Custom Data/earth_fix.dat
Custom Data/CIFP/
Custom Data/airspaces/airspace.txt
Custom Data/1200 atc data/Earth nav data/atc.dat
Custom Data/little_navmap_db/little_navmap_navigraph.sqlite
```

The last one must be in exactly that place. If Little Navmap keeps its own copy somewhere else, the console does not see it.

New data comes out every 28 days. Update both entries together, then restart the console. SimBrief has a cycle of its own, shown on your flight plan; controllers know your route best when the two match.

## 3. Unzip the console

Unzip the download and move the `zoal-atc-console` folder to your home folder, the one with your name. On Windows that is `C:\Users\` and your name. If unzipping made a folder with a longer name, the one to move is inside it. It holds:

| | |
| --- | --- |
| `INSTALL.pdf`, `INSTALL.md` | This guide |
| `start-mac.command` | Starts the console on a Mac |
| `start-windows.bat` | Starts the console on Windows |
| `start-linux.sh` | Starts the console on Linux |
| `config.yaml` | Your settings |
| `timetable.sqlite` | The airline schedule the AI aircraft fly |
| `programs` | The console itself, for each system. You do not need to open it |

Use the start file for your system, and ignore the other two. Keep everything together in this folder.

The programs are not signed with a developer certificate, so a Mac or Windows blocks them until you allow them. Only do this if you got the zip from someone you trust.

**Mac.** In Terminal, run this once:

```sh
xattr -dr com.apple.quarantine ~/zoal-atc-console
```

**Windows.** In PowerShell, run this once:

```powershell
Get-ChildItem "$HOME\zoal-atc-console" -Recurse | Unblock-File
```

Both remove the "downloaded from the internet" mark from this one folder.

**Linux.** There is nothing to do.

## 4. Tell it where X-Plane is

X-Plane keeps a list of its folders on your computer. This shows it:

```sh
# Mac
cat ~/Library/Preferences/x-plane_install_12.txt

# Linux
cat ~/.x-plane/x-plane_install_12.txt
```

```powershell
# Windows
Get-Content "$env:LOCALAPPDATA\x-plane_install_12.txt"
```

Open `config.yaml`, in the `zoal-atc-console` folder, with a text editor. Notepad is fine on Windows. On a Mac, this opens it:

```sh
open -e ~/zoal-atc-console/config.yaml
```

Find the `xplane:` line and put your folder there. Spaces are fine. Do not put quotes around it. For example:

```yaml
# Mac
xplane: /Users/anna/X-Plane 12
# Windows
xplane: C:\X-Plane 12
# Linux
xplane: /home/anna/X-Plane 12
```

There must be only one `xplane:` line. Save and close. Everything else is already set for Codex. For Copilot or buttons only, change the one line from step 1 too.

## 5. Start the console

**Mac.** Double-click `start-mac.command`.

**Windows.** Double-click `start-windows.bat`. If Windows says it protected your PC, click **More info**, then **Run anyway**.

**Linux.** Run:

```sh
~/zoal-atc-console/start-linux.sh
```

It reads X-Plane's airports and airways first. This takes about half a minute on a fast computer and longer on a slower one, and it happens at every start. Many lines go by, and then it can look stuck for a while. That is normal.

It is ready when it prints this:

```text
config      /Users/anna/zoal-atc-console/config.yaml
redis       in this process — nothing persists across a restart
aircraft    ws://127.0.0.1:8765/plugin
...
language    the codex CLI, on its default model
dashboard   http://127.0.0.1:8765/dashboard  (no credential: open)
```

Higher up, the line with `navdata dataset ready` says which navigation data it read: an `AIRAC` number if you did step 2, or `using the data X-Plane shipped` if you did not. With the second Navigraph entry installed there is also a line with `navigraph airport frequencies added`.

Keep the window open while you fly. Open <http://127.0.0.1:8765/dashboard> in a browser to see the controllers and traffic.

## 6. Connect the plugin

The plugin uses the public console until you point it at yours.

1. Start X-Plane once with the plugin installed, then quit. The plugin writes its settings file.
2. Open that file with a text editor. It is `zoal_atc.cfg`, in `Output/preferences` inside your X-Plane folder.
3. Add this line at the end, and save:

   ```ini
   url = ws://127.0.0.1:8765/plugin
   ```

   It must start with `ws://`, not `wss://`, and the `:8765` is required.

4. Start X-Plane. The plugin's HUD, at the top right, should show that the console is connected.

To go back to the public console, delete that line and restart X-Plane.

## 7. Fly

1. File an IFR plan in SimBrief, and load your aircraft at the departure airport.
2. In the HUD menu, choose **Reload plan**. Your callsign appears.
3. Tune Clearance Delivery, or Ground if the airport has no Delivery, hold push-to-talk and call.

An answer usually takes 5 to 10 seconds. The [pilot's guide](https://x-z7a.github.io/zoal-atc/using-atc/) covers the rest.

**To stop**, click the console's window and press Control-C. The console forgets everything when it stops, so do not stop it during a flight. If you do, start again from your clearance.

## Changing settings

Every setting is explained in `config.yaml`. Restart the console after a change. The ones people ask about:

| You want | Change |
| --- | --- |
| No AI aircraft | `timetable: ""` |
| GitHub Copilot instead of Codex | `llm_provider: copilot` |
| A different Codex or Copilot model | `llm_model:` and the model's name |
| No cloud AI, with your own Ollama | `llm_provider: ollama`, plus `llm_url` and `llm_model` |
| No AI model, flying with buttons only | `llm_url: none` |

AI aircraft use very little of your Codex or Copilot allowance: they call the controllers without it.

### X-Plane on another computer

The console also needs an X-Plane 12 folder on this computer, to read airports from. Use the same scenery and navigation data on both.

1. In `config.yaml`, set `addr: ":8765"`, and choose a password for both `plugin_token` and `dashboard_token`.
2. Find this computer's address, for example `192.168.1.20`. On a Mac it is under **System Settings → Network**. On Windows run `ipconfig`, and on Linux `hostname -I`.
3. In `zoal_atc.cfg` on the other computer:

   ```ini
   url = ws://192.168.1.20:8765/plugin
   token = the same text as plugin_token
   ```

4. If macOS or Windows asks whether the console may accept connections, allow it. On Windows, allow **Private networks** only. On Linux, open port 8765 to your own network if you run a firewall.

Do this only on a network you trust. The passwords are sent without encryption, so never open port 8765 to the internet.

## If something goes wrong

The reason is usually in the last lines of the console's window.

| You see | Do this |
| --- | --- |
| *"console-mac" Not Opened*, or *Apple could not verify…* | Run the Mac command in step 3 |
| *Windows protected your PC* | Run the Windows command in step 3, or click **More info**, then **Run anyway** |
| `Permission denied` on Linux | Run `chmod +x ~/zoal-atc-console/start-linux.sh ~/zoal-atc-console/programs/console-linux` |
| `does not look like an X-Plane installation`, or `no such file or directory` | Fix the `xplane:` line (step 4) |
| `the CLI is not installed here` | Install Codex or Copilot (step 1), then open a new terminal window and start the console again. Or fly with buttons only: `llm_url: none` |
| `controller model is not ready` | Log in again with `codex login` or `copilot login`, update the program, or check your usage limit. To fly now, set `llm_url: none` and use the buttons |
| `unknown setting`, or a line number in `config.yaml` | Fix that line. Settings start at the left edge, with a space after the colon |
| `address already in use` | The console is already running in another window |
| The plugin says **CONSOLE UNREACHABLE** | Wait until the console is ready, then check the `url` line (step 6) |
| The log says `using the data X-Plane shipped`, but you installed Navigraph's | It went to another folder. Check the list in step 2, and that `xplane:` is the same X-Plane |
| A controller does not know your departure, arrival or a waypoint | Your flight plan is from a newer cycle than your X-Plane folder. Do step 2, or file another route |
| ATC always says "say again" | Look at the plugin's radio log to see what it heard. If that is right, check your Codex or Copilot usage limit. Buttons work meanwhile. With `llm_url: none`, only buttons work |
| `401` in X-Plane's `Log.txt` | `token` in `zoal_atc.cfg` and `plugin_token` in `config.yaml` are different |

To report a problem, open an issue on [GitHub](https://github.com/x-z7a/zoal-atc/issues) or ask on [Discord](https://discord.gg/wWbTuueRdC). Say what you said and what ATC answered. The newest file in `logs` helps, but it holds everything said on the radio and your callsign, so look through it before you share it.

## Updating and removing

**To update**, stop the console and replace the folder with the new one. Put your `xplane` line and other changes into the new `config.yaml`, and on a Mac or Windows run the command in step 3 again. Your X-Plane folder and its navigation data are not touched.

**To remove it**, delete the `zoal-atc-console` folder and the `url` line in `zoal_atc.cfg`. Nothing else is installed. Codex or Copilot is separate, and stays.
