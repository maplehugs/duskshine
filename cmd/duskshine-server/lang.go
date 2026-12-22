package main

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The site is written in English. esText maps each string to Spanish; anything
// missing falls back to English. To add a language: list it in langs and give
// tr its map.
var langs = map[string]string{"en": "English", "es": "Español"}

const langCookie = "ds_lang"

// pickLang is ?lang=, then the visitor's earlier choice, then the browser's
// first supported language, then English.
func pickLang(r *http.Request) string {
	try := []string{r.URL.Query().Get("lang")}
	if c, err := r.Cookie(langCookie); err == nil {
		try = append(try, c.Value)
	}
	// browsers list languages in order of preference, so q values can be ignored
	for _, l := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		l, _, _ = strings.Cut(strings.TrimSpace(l), ";")
		l, _, _ = strings.Cut(l, "-")
		try = append(try, strings.ToLower(l))
	}
	for _, l := range try {
		if _, ok := langs[l]; ok {
			return l
		}
	}
	return "en"
}

func tr(lang, s string) string {
	if t, ok := esText[s]; ok && lang == "es" {
		return t
	}
	return s
}

func ago(lang string, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	n, unit := 0, ""
	switch d := time.Since(t); {
	case d < time.Minute:
		return tr(lang, "now")
	case d < time.Hour:
		n, unit = int(d.Minutes()), "min"
	case d < 48*time.Hour:
		n, unit = int(d.Hours()), "h"
	default:
		n, unit = int(d.Hours()/24), tr(lang, "days")
	}
	if lang == "es" {
		return "hace " + strconv.Itoa(n) + " " + unit
	}
	return strconv.Itoa(n) + " " + unit + " ago"
}

var esText = map[string]string{
	"8 characters or more":                 "8 caracteres o más",
	"A computer’s menu, with its monitors": "Menú de una computadora para elegir el monitor",
	"Account created.":                     "Cuenta creada.",
	"Account created. Download duskshine and sign in with this email.": "Cuenta creada. Descarga duskshine e inicia sesión con este email.",
	"Account deleted.":                      "Cuenta borrada.",
	"Accounts":                              "Cuentas",
	"Admin":                                 "Administración",
	"Admin accounts can't be deleted here.": "Las cuentas de administrador no se pueden borrar aquí.",
	"All of Moonlight.":                     "Todo Moonlight.",
	"All your computers in one list. They pair by themselves the first time; after that it is one click.": "Tus computadoras en una lista. La primera vez se emparejan solas y después es un clic.",
	"Already have an account?":                            "¿Ya tienes cuenta?",
	"An email and a password. That is all you will type.": "Un email y una contraseña. Es lo único que vas a escribir.",
	"Anyone can create an account":                        "Cualquiera puede crear una cuenta",
	"As easy as Parsec, as open as Moonlight.":            "Lo fácil de Parsec, lo abierto de Moonlight.",
	"Asked for when signing up and signing in on this site. Get the keys from the Cloudflare, Google or hCaptcha dashboard.": "Se pide al registrarse y al iniciar sesión en esta página. Las llaves salen del panel de Cloudflare, Google o hCaptcha.",
	"Change":          "Cambiar",
	"Change password": "Cambiar contraseña",
	"Client settings: resolution, fps, bitrate and codec": "Ajustes del cliente: resolución, fps, bitrate y códec",
	"Complete the check that you're not a robot.":         "Completa la verificación de que no eres un robot.",
	"Connect from anywhere":                               "Conéctate desde donde sea",
	"Connections get through NAT and routers on their own, with an encrypted relay as a fallback.": "La conexión atraviesa NAT y routers por sí sola, con un relé cifrado de respaldo.",
	"Connections get through routers on their own.":                                                "La conexión atraviesa routers por sí sola.",
	"Couldn't delete the account.":                                                                 "No se pudo borrar la cuenta.",
	"Couldn't read the device list.":                                                               "No se pudo leer la lista de dispositivos.",
	"Couldn't remove the device.":                                                                  "No se pudo quitar el dispositivo.",
	"Couldn't save the settings.":                                                                  "No se pudieron guardar los ajustes.",
	"Create":                                                                                       "Crear",
	"Create a free account":                                                                        "Crear cuenta gratis",
	"Create account":                                                                               "Crear cuenta",
	"Create an account on this server and connect in a couple of minutes.":                         "Crea tu cuenta en este servidor y conéctate en un par de minutos.",
	"Create one":          "Crear una",
	"Create your account": "Crea tu cuenta",
	"Created":             "Creada",
	"Current password":    "Contraseña actual",
	"Delete":              "Borrar",
	"Delete account":      "Borrar cuenta",
	"Delete forever":      "Borrar para siempre",
	"Delete my account":   "Borrar mi cuenta",
	"Device removed. It will have to sign in again.": "Dispositivo quitado. Tendrá que iniciar sesión otra vez.",
	"Devices":          "Dispositivos",
	"Download":         "Descargar",
	"Download .apk":    "Descargar .apk",
	"Download .tar.gz": "Descargar .tar.gz",
	"Download .zip":    "Descargar .zip",
	"Each PC’s menu lets you choose which screen to see, and shows its latency and whether the connection is direct.": "Desde el menú de cada pc escoges qué pantalla ver, y ves la latencia y si la conexión es directa.",
	"Every account is a private network.":                                  "Cada cuenta es una red privada.",
	"Every account is its own private network. Nobody else sees your PCs.": "Cada cuenta es su propia red privada. Nadie más ve tus pcs.",
	"For your devices.": "Para tus equipos.",
	"Game and desktop streaming with an account, instead of IPs, ports and PINs.": "Streaming de juego y escritorio con cuentas, sin pelearte con IPs, puertos ni PINs.",
	"Go to downloads": "Ir a descargas",
	"Host settings: hosting, display, encoder and capture": "Ajustes del host: hosting, pantalla, encoder y captura",
	"Host with one switch.":                                "Hostea con un switch.",
	"Host your own server":                                 "Hostea tu propio servidor",
	"How it works":                                         "Cómo funciona",
	"Install Sunshine and open duskshine on the computer you want to reach, then sign in.": "Instala Sunshine y abre duskshine en la computadora que quieres usar desde lejos, e inicia sesión.",
	"Last seen":                              "Última vez",
	"Low latency":                            "Baja latencia",
	"Manage your devices and your password.": "Administra tus dispositivos y tu contraseña.",
	"Name":                                   "Nombre",
	"New password":                           "Nueva contraseña",
	"No account yet?":                        "¿No tienes cuenta?",
	"No devices yet. Download duskshine and sign in with this email.": "Todavía no hay dispositivos. Descarga duskshine e inicia sesión con este email.",
	"No open ports":  "Sin abrir puertos",
	"No open ports.": "Sin abrir puertos.",
	"No ports to open, no router to set up. Open source.": "Sin abrir puertos ni configurar el router. Código abierto.",
	"None":    "Ninguno",
	"Offline": "Desconectado",
	"On the other PC or your phone, pick your computer and press Connect.": "En la otra pc o en tu celular, elige tu computadora y dale a Conectar.",
	"Online":                          "En línea",
	"Only your devices":               "Solo tus equipos",
	"Only your devices.":              "Solo tus dispositivos.",
	"Open it, pick your PC, connect.": "Abres, eliges tu pc y te conectas.",
	"Open source":                     "Código abierto",
	"Password":                        "Contraseña",
	"Password changed.":               "Contraseña cambiada.",
	"Pick the monitor.":               "Elige el monitor.",
	"Play or work on your PC from another computer or your phone. Sign in and go.":                                                                 "Juega o trabaja en tu pc desde otra computadora o tu celular. Inicias sesión y listo.",
	"Play or work on your computer from another PC or your phone, with the low latency of Sunshine and Moonlight. Sign in, pick your PC, connect.": "Juega o trabaja en tu computadora desde otra pc o tu celular, con la latencia baja de Sunshine y Moonlight. Inicias sesión, eliges tu pc y te conectas.",
	"Play or work on your computer from another PC or your phone. Open source remote desktop and game streaming built on Sunshine and Moonlight.":  "Juega o trabaja en tu computadora desde otra pc o tu celular. Escritorio remoto y streaming de juegos de código abierto, hecho con Sunshine y Moonlight.",
	"Portable, nothing to install. Moonlight is included.":                                                                                         "Portable, sin instalar. Trae Moonlight incluido.",
	"Privacy":             "Privacidad",
	"Remove":              "Quitar",
	"Repeat the new one":  "Repite la nueva",
	"Repeat the password": "Repite la contraseña",
	"Resolution, fps, bitrate, codec, HDR, mouse and controllers, each with a short explanation.": "Resolución, fps, bitrate, códec, HDR, mouse y controles, con una explicación en cada opción.",
	"Save":                              "Guardar",
	"Server":                            "Servidor",
	"Settings saved.":                   "Ajustes guardados.",
	"Sign in":                           "Iniciar sesión",
	"Sign out":                          "Salir",
	"Sign-up and captcha":               "Registro y captcha",
	"Sign-up is closed on this server.": "El registro está cerrado en este servidor.",
	"Sign-up is closed on this server. Ask whoever runs it for an account.":                                               "El registro está cerrado en este servidor. Pídele una cuenta a quien lo administra.",
	"Signs out all your devices and erases your email, password and device names from this server. This can’t be undone.": "Cierra la sesión de todos tus dispositivos y borra tu email, tu contraseña y los nombres de tus equipos de este servidor. No se puede deshacer.",
	"Site key (public)":                "Site key (pública)",
	"Something went wrong, try again.": "Algo falló, intenta de nuevo.",
	"Source":                           "Código",
	"Status":                           "Estado",
	"Straight between devices":         "Directo entre equipos",
	"Straight between your devices.":   "Directo entre tus equipos.",
	"Sunshine and Moonlight underneath: hardware HEVC and AV1, 4K and high frame rates.":    "Sunshine y Moonlight por debajo: HEVC y AV1, hasta 4K y 120 fps.",
	"Sunshine’s display, encoder and capture options, and its full panel when you need it.": "Pantalla, encoder y captura de Sunshine, y su panel completo si lo necesitas.",
	"That account doesn't exist.":                          "Esa cuenta no existe.",
	"That email already has an account.":                   "Ese email ya tiene una cuenta.",
	"That email isn't valid.":                              "Ese email no es válido.",
	"The app":                                              "La app",
	"The current password is wrong.":                       "La contraseña actual no es correcta.",
	"The duskshine app: picking a computer and connecting": "La app de duskshine: elegir una computadora y conectarse",
	"The first time you connect to a PC it pairs by itself, with no PIN.":       "La primera vez que te conectas a una pc se empareja sola, sin PIN.",
	"The new passwords don't match.":                                            "Las contraseñas nuevas no coinciden.",
	"The password must have between 8 and 72 characters.":                       "La contraseña debe tener entre 8 y 72 caracteres.",
	"The passwords don't match.":                                                "Las contraseñas no coinciden.",
	"Three steps.":                                                              "Tres pasos y ya.",
	"To connect from a phone or tablet.":                                        "Para conectarte desde el celular o una tablet.",
	"Too many attempts, wait a while.":                                          "Demasiados intentos, espera un rato.",
	"Too many new accounts from this connection, try again later.":              "Demasiadas cuentas nuevas desde esta conexión, intenta más tarde.",
	"Turn on Hosting on your PC":                                                "Activa Hosting en tu pc",
	"Uses your distro’s Sunshine to host and Moonlight to connect.":             "Usa el Sunshine de tu distro para hostear y Moonlight para conectarse.",
	"Video doesn’t go through this server unless a direct path fails.":          "El video no pasa por este servidor, salvo que falle la conexión directa.",
	"Video goes from your PC to your screen. This server only introduces them.": "El video va de tu pc a tu pantalla. Este servidor solo los presenta.",
	"When off, only admins can create accounts, from this page.":                "Si lo apagas, solo los admins crean cuentas desde aquí.",
	"When you open the app, use this server:":                                   "Al abrir la app usa este servidor:",
	"Why duskshine":                                 "Por qué duskshine",
	"Windows (portable), Linux and Android.":        "Windows (portable), Linux y Android.",
	"Wrong email or password.":                      "Email o contraseña incorrectos.",
	"You can't delete your own account here.":       "No puedes borrar tu propia cuenta desde aquí.",
	"You will sign in with it on all your devices.": "Con esta cuenta inicias sesión en todos tus dispositivos.",
	"Your PC is waiting.":                           "Tu pc te está esperando.",
	"Your PC, on":                                   "Tu pc, en",
	"Your account":                                  "Tu cuenta",
	"Your computers, from anywhere":                 "Tus computadoras, desde cualquier lado",
	"Your computers, from anywhere.":                "Tus computadoras, desde cualquier lado.",
	"accounts":                                      "cuentas",
	"any":                                           "cualquier",
	"built with Sunshine and Moonlight":             "hecho con Sunshine y Moonlight",
	"days":                                          "días",
	"devices":                                       "dispositivos",
	"now":                                           "ahora",
	"online":                                        "en línea",
	"online now":                                    "en línea ahora",
	"saved, leave empty to keep it":                 "guardada · vacío = no cambiarla",
	"screen.":                                       "pantalla.",
}
