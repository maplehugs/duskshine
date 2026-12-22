# Privacy policy

duskshine sends no telemetry. Tailscale's log upload is turned off in the code.

The app only talks to the duskshine server that you pick at sign-in, and to your
own devices. The default is https://ds.5maple.com and you can use your own. The
server stores your email, a bcrypt hash of your password, your device names, a
hash that identifies each device, and the network addresses your devices use to
find each other. If the server has a captcha, its provider sees your visit to the
sign-up and sign-in pages.

The server does not see the stream. Video, audio and input go directly between
your devices, end-to-end encrypted with WireGuard; only if a direct path fails do
they go through the server's encrypted relay. You can remove devices or delete
your account on the server's web page.

The program does not transfer any other information to other networked systems
unless the user or the person operating it specifically asks it to.
