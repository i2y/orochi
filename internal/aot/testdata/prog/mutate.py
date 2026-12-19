# Code of another module that rebinds and deletes an attribute of geom
# while the program runs. The drivers import it by __import__, so that
# discovery does not follow it: it is not a module of the program.

import geom


def rebind_area(x):
    geom.area = lambda i: -1000 * i
    return x


def delete_area(x):
    del geom.area
    return x
