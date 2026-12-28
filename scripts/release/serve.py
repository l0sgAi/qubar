"""隔离回退演练，模拟 GitHub Pages 的 SPA 404 行为。"""
import os
from http.server import HTTPServer, SimpleHTTPRequestHandler


class Pages(SimpleHTTPRequestHandler):
    def send_error(self, code, message=None, explain=None):
        if code == 404:
            self.send_response(404)
            self.end_headers()
            with open("404.html", "rb") as page:
                self.wfile.write(page.read())
        else:
            super().send_error(code, message, explain)


os.chdir("/site")
HTTPServer(("127.0.0.1", 8091), Pages).serve_forever()
